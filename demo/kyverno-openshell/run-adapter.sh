#!/usr/bin/env bash
# Builds and runs the OpenShell middleware adapter in the foreground, printing one line per
# decision. It reads MCP bodies only (/mcp), and refuses anything there but one JSON-RPC message (a
# batch would go unread). Other requests on the same hosts, such as model calls,
# are decided without their body.
set -euo pipefail
cd "$(dirname "$0")/../../middleware/kyverno"
go build -o "${TMPDIR:-/tmp}/openshell-kyverno" .
exec "${TMPDIR:-/tmp}/openshell-kyverno" --listen 0.0.0.0:50051 --authz-url http://127.0.0.1:9081 \
  --authz-timeout 1800ms --body-paths /mcp --jsonrpc-paths /mcp "$@"
