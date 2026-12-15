#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

cat > "$tmp/docker" <<'EOF'
#!/usr/bin/env bash
[[ "$*" == "buildx imagetools inspect ghcr.io/kyverno/assistant:v1.2.3" ]] || exit 2
count="$(cat "$DOCKER_COUNT" 2>/dev/null || echo 0)"
count=$((count + 1))
echo "$count" > "$DOCKER_COUNT"
((count >= DOCKER_SUCCESS_AT))
EOF
cat > "$tmp/sleep" <<'EOF'
#!/usr/bin/env bash
echo "$1" >> "$SLEEP_LOG"
EOF
chmod +x "$tmp/docker" "$tmp/sleep"

export PATH="$tmp:$PATH"
export DOCKER_COUNT="$tmp/docker-count"
export SLEEP_LOG="$tmp/sleep-log"
export WAIT_FOR_IMAGE_INTERVAL_SECONDS=0

# A delayed image becomes available without waiting longer than necessary.
export DOCKER_SUCCESS_AT=3 WAIT_FOR_IMAGE_ATTEMPTS=5
bash "$here/wait-for-image.sh" ghcr.io/kyverno/assistant:v1.2.3
[[ "$(cat "$DOCKER_COUNT")" == 3 ]]
[[ "$(wc -l < "$SLEEP_LOG" | tr -d ' ')" == 2 ]]

# A missing image fails after the final attempt and never publishes the release.
rm -f "$DOCKER_COUNT" "$SLEEP_LOG"
export DOCKER_SUCCESS_AT=99 WAIT_FOR_IMAGE_ATTEMPTS=2
if bash "$here/wait-for-image.sh" ghcr.io/kyverno/assistant:v1.2.3; then
  echo "expected a failure when the image is absent" >&2
  exit 1
fi
[[ "$(cat "$DOCKER_COUNT")" == 2 ]]
[[ "$(wc -l < "$SLEEP_LOG" | tr -d ' ')" == 1 ]]

echo "ok"
