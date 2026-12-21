package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"slices"
	"strings"
	"time"

	ext "github.com/kyverno/assistant/middleware/kyverno/gen/extensionv1"
	mw "github.com/kyverno/assistant/middleware/kyverno/gen/middlewarev1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	manifestName       = "kyverno/openshell-authz"
	contractCapability = "openshell.supervisor-middleware.contract"
	httpHooks          = "openshell.supervisor-middleware.http-hooks"
)

var version = "dev"

type server struct {
	mw.UnimplementedSupervisorMiddlewareServer
	mw.UnimplementedHttpHooksServer
	authz   *authzClient
	maxBody uint64
	// bodyPaths limits body inspection to paths with these prefixes; empty reads every body. Other
	// requests are decided without their body, such as model calls that share a host with MCP.
	bodyPaths []string
	// jsonrpcPaths are paths whose bodies are JSON-RPC, such as MCP. Kyverno reads one message per
	// request, so anything else on them (a batch, invalid JSON) is denied instead of passed unread.
	jsonrpcPaths []string
	logger       *log.Logger
}

func (s *server) readsBody(path string) bool {
	if len(s.bodyPaths) == 0 || s.isJSONRPC(path) {
		return true
	}
	return slices.ContainsFunc(s.bodyPaths, func(p string) bool { return strings.HasPrefix(path, p) })
}

func (s *server) isJSONRPC(path string) bool {
	return slices.ContainsFunc(s.jsonrpcPaths, func(p string) bool { return strings.HasPrefix(path, p) })
}

// singleJSONObject reports whether body is one JSON object, the only JSON-RPC shape Kyverno parses.
func singleJSONObject(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed)
}

func (s *server) register(g *grpc.Server) {
	mw.RegisterSupervisorMiddlewareServer(g, s)
	mw.RegisterHttpHooksServer(g, s)
}

// Describe advertises one binding, HTTP requests before credentials are injected, and requires
// HTTP hooks (OpenShell 0.1.9 or later).
func (s *server) Describe(_ context.Context, req *mw.MiddlewareDescribeRequest) (*mw.MiddlewareManifest, error) {
	if gw := req.GetGateway(); gw != nil {
		if gw.GetProtocolVersion().GetMajor() != 1 {
			return nil, status.Errorf(codes.FailedPrecondition, "unsupported middleware protocol %d.%d, need 1.x",
				gw.GetProtocolVersion().GetMajor(), gw.GetProtocolVersion().GetMinor())
		}
		if !slices.Contains(gw.GetSupportedCapabilities(), httpHooks) {
			return nil, status.Errorf(codes.FailedPrecondition, "this OpenShell does not support %s; use 0.1.9 or later", httpHooks)
		}
	}
	return &mw.MiddlewareManifest{
		Name:           manifestName,
		ServiceVersion: version,
		Bindings: []*mw.MiddlewareBinding{{
			Operation:       mw.SupervisorMiddlewareOperation_SUPERVISOR_MIDDLEWARE_OPERATION_HTTP_REQUEST,
			Phase:           mw.SupervisorMiddlewarePhase_SUPERVISOR_MIDDLEWARE_PHASE_PRE_CREDENTIALS,
			MaxPayloadBytes: s.maxBody,
		}},
		Extension: &ext.PeerMetadata{
			ProtocolVersion:       &ext.ProtocolVersion{Major: 1, Minor: 0},
			ImplementationName:    manifestName,
			ImplementationVersion: version,
			SupportedCapabilities: []string{contractCapability, httpHooks},
			RequiredCapabilities:  []string{contractCapability, httpHooks},
		},
	}, nil
}

// ValidateConfig accepts an empty config. Policy lives in Kyverno, not in the OpenShell policy entry.
func (s *server) ValidateConfig(_ context.Context, req *mw.ValidateConfigRequest) (*mw.ValidateConfigResponse, error) {
	if n := len(req.GetConfig().GetFields()); n > 0 {
		return &mw.ValidateConfigResponse{Reason: "kyverno middleware takes no config; write Kyverno policies instead"}, nil
	}
	return &mw.ValidateConfigResponse{Valid: true}, nil
}

// EvaluateHttpRequestHook handles one request: decide at preflight when there is no body to read,
// otherwise read the whole body and decide then.
func (s *server) EvaluateHttpRequestHook(stream mw.HttpHooks_EvaluateHttpRequestHookServer) error {
	ctx := stream.Context()
	var pending *request
	for {
		event, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch e := event.GetEvent().(type) {
		case *mw.HttpRequestHookEvent_Preflight:
			p := e.Preflight
			r := request{target: p.GetRequest().GetTarget(), headers: p.GetRequest().GetHeaders(), context: p.GetContext()}
			max, inspect := s.bodyLimit(p)
			switch {
			case bodyless(p), !s.readsBody(r.target.GetPath()):
				// Kyverno still decides, from the method, path and headers.
				return s.send(stream, preflightReply(s.decide(ctx, r)))
			case !inspect:
				// A body we are not offered (compressed, too large, ...) can't be checked: fail closed.
				d := decision{reason: "request body cannot be inspected", code: "kyverno_cannot_inspect"}
				s.log(r, d, 0)
				return s.send(stream, denyReply(d))
			}
			pending = &r
			if err := s.send(stream, &mw.HttpRequestHookResult{Result: &mw.HttpRequestHookResult_PreflightResult{
				PreflightResult: &mw.HttpPreflightResult{Decision: &mw.HttpPreflightResult_Inspect{
					Inspect: &mw.HttpInspect{Mode: &mw.HttpInspect_WholeBody{WholeBody: &mw.HttpWholeBodyMode{MaxBodyBytes: max}}},
				}},
			}}); err != nil {
				return err
			}
		case *mw.HttpRequestHookEvent_Begin:
			if pending == nil {
				return status.Error(codes.FailedPrecondition, "begin before preflight")
			}
			if h := e.Begin.GetHeaders(); len(h) > 0 {
				pending.headers = h
			}
		case *mw.HttpRequestHookEvent_WholeBody:
			if pending == nil {
				return status.Error(codes.FailedPrecondition, "body before preflight")
			}
			pending.body = e.WholeBody.GetData()
			if s.isJSONRPC(pending.target.GetPath()) && !singleJSONObject(pending.body) {
				d := decision{reason: "only single JSON-RPC messages are checked; batches and other bodies are refused", code: "kyverno_not_single_message"}
				s.log(*pending, d, 0)
				return s.send(stream, denyReply(d))
			}
			d := s.decide(ctx, *pending)
			if !d.allow {
				return s.send(stream, denyReply(d))
			}
			return s.send(stream, &mw.HttpRequestHookResult{Result: &mw.HttpRequestHookResult_WholeBodyResult{
				WholeBodyResult: &mw.HttpWholeBodyResult{Body: &mw.HttpWholeBodyResult_Unchanged{Unchanged: &mw.HttpUnchanged{}}},
			}})
		case *mw.HttpRequestHookEvent_SessionEnd:
			return nil
		default:
			return status.Error(codes.InvalidArgument, "unexpected event; only WHOLE_BODY is used")
		}
	}
}

func (s *server) send(stream mw.HttpHooks_EvaluateHttpRequestHookServer, r *mw.HttpRequestHookResult) error {
	return stream.Send(r)
}

func (s *server) decide(ctx context.Context, r request) decision {
	start := time.Now()
	d := s.authz.decide(ctx, r)
	s.log(r, d, time.Since(start))
	return d
}

// bodyLimit returns the WHOLE_BODY size to ask for, and whether WHOLE_BODY is offered at all.
func (s *server) bodyLimit(p *mw.HttpRequestHookPreflight) (uint64, bool) {
	if !slices.Contains(p.GetPermittedBodyModes(), mw.HttpBodyMode_HTTP_BODY_MODE_WHOLE_BODY) {
		return 0, false
	}
	max := min(s.maxBody, p.GetLimits().GetMaxWholeBodyBytes())
	if d := p.DeclaredBodyBytes; d != nil && *d > max {
		return 0, false
	}
	return max, max > 0
}

func bodyless(p *mw.HttpRequestHookPreflight) bool {
	if d := p.DeclaredBodyBytes; d != nil {
		return *d == 0
	}
	m := strings.ToUpper(p.GetRequest().GetTarget().GetMethod())
	return (m == "GET" || m == "HEAD" || m == "OPTIONS") && !slices.Contains(p.GetPermittedBodyModes(), mw.HttpBodyMode_HTTP_BODY_MODE_WHOLE_BODY)
}

func preflightReply(d decision) *mw.HttpRequestHookResult {
	if !d.allow {
		return denyReply(d)
	}
	return &mw.HttpRequestHookResult{Result: &mw.HttpRequestHookResult_PreflightResult{
		PreflightResult: &mw.HttpPreflightResult{Decision: &mw.HttpPreflightResult_ContinueWithoutBody{ContinueWithoutBody: &mw.HttpContinue{}}},
	}}
}

func denyReply(d decision) *mw.HttpRequestHookResult {
	reason := d.reason
	if len(reason) > 4000 {
		reason = reason[:4000]
	}
	return &mw.HttpRequestHookResult{Result: &mw.HttpRequestHookResult_Deny{Deny: &mw.HttpDenial{
		Diagnostics: &mw.MiddlewareDiagnostics{Reason: reason, ReasonCode: d.code},
	}}}
}

// log writes one JSON line per decision, for the demo terminal and for debugging.
func (s *server) log(r request, d decision, took time.Duration) {
	entry := map[string]any{
		"time":     time.Now().UTC().Format(time.RFC3339),
		"decision": map[bool]string{true: "allow", false: "deny"}[d.allow],
		"sandbox":  r.context.GetSandbox(),
		"binary":   r.context.GetOriginatingProcess().GetBinary(),
		"method":   r.target.GetMethod(),
		"host":     r.target.GetHost(),
		"path":     r.target.GetPath(),
		"ms":       took.Milliseconds(),
	}
	if tool, args := mcpCall(r.body); tool != "" {
		entry["tool"] = tool
		entry["args"] = args
	}
	if !d.allow {
		entry["reason"] = d.reason
		entry["code"] = d.code
	}
	line, _ := json.Marshal(entry)
	s.logger.Println(string(line))
}

// mcpCall pulls the tool name and its target arguments out of an MCP tools/call body, for the log.
func mcpCall(body []byte) (string, map[string]any) {
	var call struct {
		Method string `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &call) != nil || call.Method != "tools/call" {
		return "", nil
	}
	args := map[string]any{}
	for _, k := range []string{"owner", "repo", "issue_number", "pullNumber", "pull_number", "labels", "method"} {
		if v, ok := call.Params.Arguments[k]; ok {
			args[k] = v
		}
	}
	return call.Params.Name, args
}
