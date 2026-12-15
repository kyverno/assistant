#!/usr/bin/env bash
# Do not publish a kai formula that points to an image tag that is not pullable yet.
set -euo pipefail

image="${1:?usage: wait-for-image.sh IMAGE}"
attempts="${WAIT_FOR_IMAGE_ATTEMPTS:-60}"
interval="${WAIT_FOR_IMAGE_INTERVAL_SECONDS:-30}"

for ((attempt = 1; attempt <= attempts; attempt++)); do
  if docker buildx imagetools inspect "$image" >/dev/null 2>&1; then
    echo "Image available: $image"
    exit 0
  fi
  if ((attempt < attempts)); then
    echo "Waiting for $image (attempt $attempt/$attempts)"
    sleep "$interval"
  fi
done

echo "Image $image did not become available after $attempts attempts" >&2
exit 1
