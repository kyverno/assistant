// Command openshell-kyverno is an OpenShell supervisor middleware that sends each HTTP request a
// sandbox makes to a Kyverno AuthZ server (evaluation mode HTTP) and enforces its decision. It
// holds no policy itself: allow and deny come from Kyverno ValidatingPolicies.
package main

import (
	"flag"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"google.golang.org/grpc"
)

func main() {
	listen := flag.String("listen", ":50051", "address to serve gRPC on (plaintext)")
	authzURL := flag.String("authz-url", "http://127.0.0.1:9081", "Kyverno AuthZ HTTP server")
	timeout := flag.Duration("authz-timeout", 1800*time.Millisecond, "time limit for one Kyverno decision; keep it under the middleware timeout in gateway.toml")
	maxBody := flag.Uint64("max-body", 1<<20, "largest request body to inspect, in bytes")
	bodyPaths := flag.String("body-paths", "", "comma-separated path prefixes whose request bodies Kyverno sees, e.g. /mcp; empty means every path")
	jsonrpcPaths := flag.String("jsonrpc-paths", "", "comma-separated path prefixes whose bodies are JSON-RPC (MCP), e.g. /mcp; anything but a single message there is denied")
	flag.Parse()

	logger := log.New(os.Stdout, "", 0)
	lis, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	// A 1 MiB body plus the rest of the event fits well under 4.5 MiB.
	g := grpc.NewServer(grpc.MaxRecvMsgSize(4*1024*1024 + 512*1024))
	s := &server{authz: newAuthzClient(*authzURL, *timeout), maxBody: *maxBody, bodyPaths: splitList(*bodyPaths), jsonrpcPaths: splitList(*jsonrpcPaths), logger: logger}
	s.register(g)
	log.Printf("openshell-kyverno %s listening on %s, asking %s", version, *listen, *authzURL)
	if err := g.Serve(lis); err != nil {
		log.Fatal(err)
	}
}

func splitList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
