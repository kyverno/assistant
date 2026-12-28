#!/usr/bin/env bash
# Do not publish a kai formula until the matching image has a valid signature.
set -euo pipefail

image="${1:?usage: wait-for-image.sh IMAGE}"
identity="https://github.com/kyverno/assistant/.github/workflows/container-image.yml@refs/tags/${GITHUB_REF_NAME:?GITHUB_REF_NAME must be set}"
attempts="${WAIT_FOR_IMAGE_ATTEMPTS:-60}"
interval="${WAIT_FOR_IMAGE_INTERVAL_SECONDS:-30}"

for ((attempt = 1; attempt <= attempts; attempt++)); do
  if cosign verify "$image" \
    --certificate-identity "$identity" \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null 2>&1; then
    echo "Signed image available: $image"
    exit 0
  fi
  if ((attempt < attempts)); then
    echo "Waiting for $image (attempt $attempt/$attempts)"
    sleep "$interval"
  fi
done

echo "Image $image did not become verifiable after $attempts attempts" >&2
exit 1
