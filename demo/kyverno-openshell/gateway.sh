#!/usr/bin/env bash
# Registers the Kyverno middleware adapter with the local OpenShell gateway (Homebrew install), or
# removes it. Uses a drop-in file next to gateway.toml, so the base config stays as it is.
# Restarting the gateway affects every sandbox on it. While registered, the gateway only starts if
# the adapter is running (run-adapter.sh).
#   gateway.sh enable | disable | status
set -euo pipefail
DIR="$(brew --prefix)/var/openshell/gateway.d"
FILE="$DIR/kyverno.toml"
# The gateway runs on the Mac and the sandbox supervisors in Docker Desktop's VM: both reach the
# Mac on its LAN address. Override with KYVERNO_ADAPTER_HOST.
HOST="${KYVERNO_ADAPTER_HOST:-$(ipconfig getifaddr en0 2>/dev/null || ipconfig getifaddr en1)}"

restart() {
  brew services restart openshell >/dev/null
  for _ in $(seq 1 30); do openshell status >/dev/null 2>&1 && { echo "gateway is up"; return; }; sleep 2; done
  echo "the gateway did not come back; see $(brew --prefix)/var/log/openshell/openshell-gateway.err.log" >&2
  exit 1
}

case "${1:-status}" in
  enable)
    [ -n "$HOST" ] || { echo "no LAN address found; set KYVERNO_ADAPTER_HOST" >&2; exit 1; }
    nc -z "$HOST" 50051 || { echo "the adapter is not listening on $HOST:50051; start run-adapter.sh first" >&2; exit 1; }
    mkdir -p "$DIR"
    cat > "$FILE" <<EOF
# Kyverno policies for sandbox HTTP requests (demo/kyverno-openshell). Remove this file and restart
# the gateway to turn it off: demo/kyverno-openshell/gateway.sh disable
[openshell]
version = 2

[[openshell.supervisor.middleware]]
name = "kyverno"
grpc_endpoint = "http://$HOST:50051"
allow_insecure_transport = true
max_payload_bytes = 1048576
timeout = "2s"
binding_policy = "allowlist"
bindings = ["http_request_pre_credentials"]
EOF
    echo "wrote $FILE (adapter at $HOST:50051)"
    restart ;;
  disable)
    rm -f "$FILE"
    echo "removed $FILE"
    restart ;;
  status)
    if [ -f "$FILE" ]; then cat "$FILE"; else echo "not registered"; fi ;;
  *) echo "usage: gateway.sh enable|disable|status" >&2; exit 2 ;;
esac
