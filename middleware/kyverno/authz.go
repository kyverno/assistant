package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	mw "github.com/kyverno/assistant/middleware/kyverno/gen/middlewarev1"
)

// Context headers the adapter adds to every request it sends to Kyverno, so policies can tell
// sandboxes and programs apart. Any header with this prefix that came from the sandbox is dropped
// first, so the agent cannot set them itself.
const contextHeaderPrefix = "x-openshell-"

// request is what the adapter knows about one HTTP request from the sandbox.
type request struct {
	target  *mw.HttpRequestTarget
	headers []*mw.HttpHeader
	context *mw.RequestContext
	body    []byte
}

// decision is Kyverno's answer for one request.
type decision struct {
	allow bool
	// reason is Kyverno's message. OpenShell keeps it out of the sandbox's response and its logs.
	reason string
	// code is the audit-safe reason code OpenShell may return to the sandbox.
	code string
}

// authzClient asks a kyverno-authz HTTP server (evaluation mode HTTP) for a decision. The server
// reads the request to check from the body of its own request (nested request).
type authzClient struct {
	url    string
	client *http.Client
}

func newAuthzClient(url string, timeout time.Duration) *authzClient {
	return &authzClient{url: url, client: &http.Client{Timeout: timeout}}
}

func (a *authzClient) decide(ctx context.Context, r request) decision {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.url, bytes.NewReader(nestedRequest(r)))
	if err != nil {
		return unavailable(err)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return unavailable(err)
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	reason := strings.TrimSpace(string(msg))
	switch {
	case resp.StatusCode == http.StatusOK:
		return decision{allow: true}
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized:
		if reason == "" {
			reason = "denied by Kyverno policy"
		}
		return decision{reason: reason, code: reasonCode(reason)}
	default:
		// A policy error, a bad request or anything unexpected: fail closed.
		return decision{reason: fmt.Sprintf("kyverno-authz returned %d: %s", resp.StatusCode, reason), code: "kyverno_error"}
	}
}

func unavailable(err error) decision {
	return decision{reason: "kyverno-authz unavailable: " + err.Error(), code: "kyverno_unavailable"}
}

// nestedRequest renders the sandbox's request as HTTP/1.1 bytes, the form kyverno-authz parses
// with http.ReadRequest.
func nestedRequest(r request) []byte {
	var b bytes.Buffer
	t := r.target
	uri := t.GetPath()
	if uri == "" {
		uri = "/"
	}
	if t.GetQuery() != "" {
		uri += "?" + t.GetQuery()
	}
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\n", t.GetMethod(), uri)
	fmt.Fprintf(&b, "Host: %s\r\n", t.GetHost())
	for _, h := range r.headers {
		name := strings.ToLower(h.GetName())
		switch {
		case name == "host", name == "content-length", name == "transfer-encoding", name == "connection":
			continue
		case strings.HasPrefix(name, contextHeaderPrefix):
			continue
		case strings.ContainsAny(h.GetName()+h.GetValue(), "\r\n"):
			continue
		}
		fmt.Fprintf(&b, "%s: %s\r\n", h.GetName(), h.GetValue())
	}
	for name, value := range contextHeaders(r) {
		if value != "" && !strings.ContainsAny(value, "\r\n") {
			fmt.Fprintf(&b, "%s: %s\r\n", name, value)
		}
	}
	fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n", len(r.body))
	b.Write(r.body)
	return b.Bytes()
}

func contextHeaders(r request) map[string]string {
	c := r.context
	return map[string]string{
		"X-Openshell-Sandbox-Id": c.GetSandboxId(),
		"X-Openshell-Sandbox":    c.GetSandbox(),
		"X-Openshell-Workspace":  c.GetWorkspace(),
		"X-Openshell-Binary":     c.GetOriginatingProcess().GetBinary(),
		"X-Openshell-Request-Id": c.GetRequestId(),
		"X-Openshell-Scheme":     r.target.GetScheme(),
	}
}

var nonCode = regexp.MustCompile(`[^a-z0-9]+`)
var leadingCode = regexp.MustCompile(`^([a-z0-9][a-z0-9-]{0,40}): `)

// reasonCode turns a deny message into the reason code OpenShell shows the sandbox: lowercase letters,
// digits and underscores, at most 64 bytes. A message that starts with a short code ("pr-not-ready: ...")
// gives kyverno_pr_not_ready; any other message is slugged whole.
func reasonCode(reason string) string {
	if m := leadingCode.FindStringSubmatch(reason); m != nil {
		reason = m[1]
	}
	slug := strings.Trim(nonCode.ReplaceAllString(strings.ToLower(reason), "_"), "_")
	code := "kyverno_" + slug
	if slug == "" {
		code = "kyverno_denied"
	}
	if len(code) > 64 {
		code = strings.TrimRight(code[:64], "_")
	}
	return code
}
