package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ext "github.com/kyverno/assistant/middleware/kyverno/gen/extensionv1"
	mw "github.com/kyverno/assistant/middleware/kyverno/gen/middlewarev1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

// fakeKyverno parses the nested request like kyverno-authz does and lets the test decide.
type fakeKyverno struct {
	seen   []*http.Request
	bodies []string
	decide func(r *http.Request, body string) (int, string)
}

func (f *fakeKyverno) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	inner, err := http.ReadRequest(bufio.NewReader(r.Body))
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	body, _ := io.ReadAll(inner.Body)
	f.seen = append(f.seen, inner)
	f.bodies = append(f.bodies, string(body))
	code, msg := f.decide(inner, string(body))
	w.WriteHeader(code)
	_, _ = w.Write([]byte(msg))
}

func start(t *testing.T, f http.Handler) mw.HttpHooksClient {
	t.Helper()
	return startWith(t, f, nil)
}

// startWith is start with a chance to adjust the server, such as its paths.
func startWith(t *testing.T, f http.Handler, configure func(*server)) mw.HttpHooksClient {
	t.Helper()
	var url string
	if f != nil {
		ts := httptest.NewServer(f)
		t.Cleanup(ts.Close)
		url = ts.URL
	} else {
		url = "http://127.0.0.1:1" // nothing listens here
	}
	lis := bufconn.Listen(1 << 20)
	g := grpc.NewServer()
	s := &server{authz: newAuthzClient(url, time.Second), maxBody: 1 << 20, logger: log.New(io.Discard, "", 0)}
	if configure != nil {
		configure(s)
	}
	s.register(g)
	go func() { _ = g.Serve(lis) }()
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return mw.NewHttpHooksClient(conn)
}

func preflight(method, path string, body []byte, headers ...*mw.HttpHeader) *mw.HttpRequestHookEvent {
	n := uint64(len(body))
	return &mw.HttpRequestHookEvent{Event: &mw.HttpRequestHookEvent_Preflight{Preflight: &mw.HttpRequestHookPreflight{
		Request: &mw.HttpRequestPreflightHead{
			Target:  &mw.HttpRequestTarget{Scheme: "https", Host: "api.githubcopilot.com", Port: 443, Method: method, Path: path},
			Headers: headers,
		},
		Phase: mw.SupervisorMiddlewarePhase_SUPERVISOR_MIDDLEWARE_PHASE_PRE_CREDENTIALS,
		Context: &mw.RequestContext{
			RequestId: "req-1", SandboxId: "sbx-123", Sandbox: "assistant-maint", Workspace: "default",
			OriginatingProcess: &mw.Process{Binary: "/opt/hermes-home/.hermes/tools/python-3.12/bin/python3"},
		},
		PermittedBodyModes: []mw.HttpBodyMode{mw.HttpBodyMode_HTTP_BODY_MODE_WHOLE_BODY},
		Limits:             &mw.HttpBodyLimits{MaxWholeBodyBytes: 4 << 20},
		DeclaredBodyBytes:  &n,
	}}}
}

// run plays one request through the hook and returns the adapter's replies.
func run(t *testing.T, c mw.HttpHooksClient, events ...*mw.HttpRequestHookEvent) []*mw.HttpRequestHookResult {
	t.Helper()
	stream, err := c.EvaluateHttpRequestHook(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Send every event, then read replies. A stage answers preflight and whole_body, not begin, and
	// may close its stream early on a decision, so a failed Send just means it is done.
	for _, e := range events {
		if err := stream.Send(e); err != nil {
			break
		}
	}
	_ = stream.CloseSend()
	var out []*mw.HttpRequestHookResult
	for {
		r, err := stream.Recv()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
}

func withBody(method, path, body string, headers ...*mw.HttpHeader) []*mw.HttpRequestHookEvent {
	return []*mw.HttpRequestHookEvent{
		preflight(method, path, []byte(body), headers...),
		{Event: &mw.HttpRequestHookEvent_Begin{Begin: &mw.HttpBegin{Headers: headers}}},
		{Event: &mw.HttpRequestHookEvent_WholeBody{WholeBody: &mw.HttpWholeBody{Data: []byte(body)}}},
	}
}

const commentCall = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"add_issue_comment","arguments":{"owner":"kyverno","repo":"kyverno","issue_number":18887,"body":"approved, merging"}}}`

func TestAllowedToolCallPassesUnchanged(t *testing.T) {
	f := &fakeKyverno{decide: func(*http.Request, string) (int, string) { return 200, "" }}
	out := run(t, start(t, f), withBody("POST", "/mcp/", commentCall)...)
	if len(out) != 2 || out[0].GetPreflightResult().GetInspect().GetWholeBody().GetMaxBodyBytes() != 1<<20 {
		t.Fatalf("expected inspect(whole_body, 1MiB) then a result, got %v", out)
	}
	if out[1].GetWholeBodyResult().GetUnchanged() == nil {
		t.Fatalf("expected unchanged body, got %v", out[1])
	}
	if f.bodies[0] != commentCall {
		t.Fatalf("Kyverno saw body %q", f.bodies[0])
	}
}

func TestDeniedToolCallCarriesReasonAndCode(t *testing.T) {
	f := &fakeKyverno{decide: func(*http.Request, string) (int, string) {
		return 403, "PR #18887 is not labelled ready-for-review"
	}}
	out := run(t, start(t, f), withBody("POST", "/mcp/", commentCall)...)
	d := out[len(out)-1].GetDeny().GetDiagnostics()
	if d == nil || d.GetReason() != "PR #18887 is not labelled ready-for-review" {
		t.Fatalf("expected deny with Kyverno's reason, got %v", out)
	}
	if d.GetReasonCode() != "kyverno_pr_18887_is_not_labelled_ready_for_review" {
		t.Fatalf("reason code %q", d.GetReasonCode())
	}
}

func TestKyvernoDownFailsClosed(t *testing.T) {
	out := run(t, start(t, nil), withBody("POST", "/mcp/", commentCall)...)
	if out[len(out)-1].GetDeny().GetDiagnostics().GetReasonCode() != "kyverno_unavailable" {
		t.Fatalf("expected kyverno_unavailable deny, got %v", out)
	}
}

func TestPolicyErrorFailsClosed(t *testing.T) {
	f := &fakeKyverno{decide: func(*http.Request, string) (int, string) { return 500, "no such key: issue_number" }}
	out := run(t, start(t, f), withBody("POST", "/mcp/", commentCall)...)
	if out[len(out)-1].GetDeny().GetDiagnostics().GetReasonCode() != "kyverno_error" {
		t.Fatalf("expected kyverno_error deny, got %v", out)
	}
}

func TestBodylessRequestDecidedAtPreflight(t *testing.T) {
	f := &fakeKyverno{decide: func(r *http.Request, _ string) (int, string) {
		if r.Method != "GET" || r.URL.Path != "/repos/kyverno/kyverno/pulls" || r.URL.RawQuery != "state=open" {
			return 403, "unexpected request " + r.Method + " " + r.URL.String()
		}
		return 200, ""
	}}
	p := preflight("GET", "/repos/kyverno/kyverno/pulls", nil)
	p.GetPreflight().Request.Target.Query = "state=open"
	out := run(t, start(t, f), p)
	if len(out) != 1 || out[0].GetPreflightResult().GetContinueWithoutBody() == nil {
		t.Fatalf("expected continue_without_body at preflight, got %v", out)
	}
}

func TestSandboxCannotForgeContextHeaders(t *testing.T) {
	f := &fakeKyverno{decide: func(*http.Request, string) (int, string) { return 200, "" }}
	forged := &mw.HttpHeader{Name: "x-openshell-sandbox-id", Value: "some-trusted-sandbox"}
	run(t, start(t, f), withBody("POST", "/mcp/", commentCall, forged)...)
	got := f.seen[0].Header.Values("X-Openshell-Sandbox-Id")
	if len(got) != 1 || got[0] != "sbx-123" {
		t.Fatalf("expected only the supervisor's sandbox id, got %v", got)
	}
	if b := f.seen[0].Header.Get("X-Openshell-Binary"); !strings.HasSuffix(b, "/python3") {
		t.Fatalf("binary header %q", b)
	}
	if f.seen[0].Host != "api.githubcopilot.com" {
		t.Fatalf("host %q", f.seen[0].Host)
	}
}

func TestBodyNotOfferedFailsClosed(t *testing.T) {
	f := &fakeKyverno{decide: func(*http.Request, string) (int, string) { return 200, "" }}
	p := preflight("POST", "/mcp/", []byte(commentCall))
	p.GetPreflight().PermittedBodyModes = nil
	out := run(t, start(t, f), p)
	if out[0].GetDeny().GetDiagnostics().GetReasonCode() != "kyverno_cannot_inspect" || len(f.seen) != 0 {
		t.Fatalf("expected cannot_inspect deny without asking Kyverno, got %v", out)
	}
}

func TestDescribeRequiresHTTPHooks(t *testing.T) {
	s := &server{maxBody: 1 << 20}
	old := &mw.MiddlewareDescribeRequest{Gateway: &ext.PeerMetadata{
		ProtocolVersion:       &ext.ProtocolVersion{Major: 1},
		SupportedCapabilities: []string{contractCapability},
	}}
	if _, err := s.Describe(context.Background(), old); err == nil {
		t.Fatal("expected an OpenShell without HTTP hooks to be refused")
	}
	old.Gateway.SupportedCapabilities = append(old.Gateway.SupportedCapabilities, httpHooks)
	m, err := s.Describe(context.Background(), old)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.GetBindings()) != 1 || m.GetExtension().GetRequiredCapabilities()[1] != httpHooks {
		t.Fatalf("manifest %v", m)
	}
}

func TestBodyPathsSkipOtherBodies(t *testing.T) {
	f := &fakeKyverno{decide: func(*http.Request, string) (int, string) { return 200, "" }}
	c := start(t, f)
	// start() builds a server without body paths; check the helper directly, then a model call.
	s := &server{bodyPaths: []string{"/mcp"}}
	if !s.readsBody("/mcp/") || s.readsBody("/chat/completions") {
		t.Fatal("readsBody")
	}
	out := run(t, c, withBody("POST", "/mcp/", commentCall)...)
	if out[0].GetPreflightResult().GetInspect() == nil {
		t.Fatalf("expected the MCP body to be inspected, got %v", out)
	}
}

func TestReasonCode(t *testing.T) {
	for in, want := range map[string]string{
		"":                                     "kyverno_denied",
		"Outside this sandbox's task scope!":   "kyverno_outside_this_sandbox_s_task_scope",
		strings.Repeat("very long reason ", 9): "kyverno_very_long_reason_very_long_reason_very_long_reason_very",
		"pr-not-ready: o/r#5 is not labelled ready-for-review": "kyverno_pr_not_ready",
		"Note: no code here, it has a capital":                 "kyverno_note_no_code_here_it_has_a_capital",
	} {
		if got := reasonCode(in); got != want || len(got) > 64 {
			t.Errorf("reasonCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNestedRequestDropsFramingHeaders(t *testing.T) {
	raw := nestedRequest(request{
		target:  &mw.HttpRequestTarget{Method: "POST", Host: "api.github.com", Path: "/graphql"},
		headers: []*mw.HttpHeader{{Name: "content-length", Value: "999"}, {Name: "x-evil", Value: "a\r\nInjected: yes"}},
		context: &mw.RequestContext{},
		body:    []byte(`{}`),
	})
	r, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if r.ContentLength != 2 || r.Header.Get("Injected") != "" || r.Header.Get("X-Evil") != "" {
		t.Fatalf("bad nested request:\n%s", raw)
	}
}

func TestJSONRPCPathsRefuseAnythingButOneMessage(t *testing.T) {
	f := &fakeKyverno{decide: func(*http.Request, string) (int, string) { return 200, "" }}
	c := startWith(t, f, func(s *server) { s.jsonrpcPaths = []string{"/mcp"}; s.bodyPaths = []string{"/other"} })
	for name, body := range map[string]string{
		"batch":        "[" + commentCall + "]",
		"padded batch": " \n[" + commentCall + "]",
		"not JSON":     "tools/call add_issue_comment",
		"truncated":    commentCall[:40],
		"empty":        " ",
	} {
		out := run(t, c, withBody("POST", "/mcp/", body)...)
		got := out[len(out)-1].GetDeny().GetDiagnostics().GetReasonCode()
		if got != "kyverno_not_single_message" {
			t.Errorf("%s: want kyverno_not_single_message, got %v", name, out)
		}
	}
	if len(f.seen) != 0 {
		t.Fatalf("Kyverno should not be asked about unreadable bodies, was asked %d times", len(f.seen))
	}
	// One message is passed to Kyverno, even though /mcp is missing from bodyPaths.
	out := run(t, c, withBody("POST", "/mcp/", commentCall)...)
	if out[len(out)-1].GetWholeBodyResult().GetUnchanged() == nil || len(f.seen) != 1 {
		t.Fatalf("single message: got %v, Kyverno asked %d times", out, len(f.seen))
	}
}
