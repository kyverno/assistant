#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

cat > "$tmp/cosign" <<'EOF'
#!/usr/bin/env bash
[[ "$#" == 6 ]] || exit 2
[[ "$1" == verify && "$2" == ghcr.io/kyverno/assistant:v1.2.3 ]] || exit 2
[[ "$3" == --certificate-identity ]] || exit 2
[[ "$5" == --certificate-oidc-issuer && "$6" == https://token.actions.githubusercontent.com ]] || exit 2
count="$(cat "$COSIGN_COUNT" 2>/dev/null || echo 0)"
count=$((count + 1))
echo "$count" > "$COSIGN_COUNT"
[[ "$4" == "https://github.com/kyverno/assistant/.github/workflows/container-image.yml@refs/tags/${COSIGN_SIGNED_TAG}" ]] || exit 1
((count >= COSIGN_SUCCESS_AT))
EOF
cat > "$tmp/sleep" <<'EOF'
#!/usr/bin/env bash
echo "$1" >> "$SLEEP_LOG"
EOF
chmod +x "$tmp/cosign" "$tmp/sleep"

export PATH="$tmp:$PATH"
export COSIGN_COUNT="$tmp/cosign-count"
export SLEEP_LOG="$tmp/sleep-log"
export WAIT_FOR_IMAGE_INTERVAL_SECONDS=0
export GITHUB_REF_NAME=v1.2.3
export COSIGN_SIGNED_TAG=v1.2.3

# A published tag is not ready until its signature verifies.
export COSIGN_SUCCESS_AT=3 WAIT_FOR_IMAGE_ATTEMPTS=5
bash "$here/wait-for-image.sh" ghcr.io/kyverno/assistant:v1.2.3
[[ "$(cat "$COSIGN_COUNT")" == 3 ]]
[[ "$(wc -l < "$SLEEP_LOG" | tr -d ' ')" == 2 ]]

# An image whose signature never verifies fails after the final attempt.
rm -f "$COSIGN_COUNT" "$SLEEP_LOG"
export COSIGN_SUCCESS_AT=99 WAIT_FOR_IMAGE_ATTEMPTS=2
if bash "$here/wait-for-image.sh" ghcr.io/kyverno/assistant:v1.2.3; then
  echo "expected a failure when the image signature cannot be verified" >&2
  exit 1
fi
[[ "$(cat "$COSIGN_COUNT")" == 2 ]]
[[ "$(wc -l < "$SLEEP_LOG" | tr -d ' ')" == 1 ]]

# A signature from another release does not verify this tag.
rm -f "$COSIGN_COUNT" "$SLEEP_LOG"
export COSIGN_SIGNED_TAG=v1.2.2 COSIGN_SUCCESS_AT=1 WAIT_FOR_IMAGE_ATTEMPTS=2
if bash "$here/wait-for-image.sh" ghcr.io/kyverno/assistant:v1.2.3; then
  echo "expected a failure when the signature belongs to another release" >&2
  exit 1
fi
[[ "$(cat "$COSIGN_COUNT")" == 2 ]]
[[ "$(wc -l < "$SLEEP_LOG" | tr -d ' ')" == 1 ]]

echo "ok"
