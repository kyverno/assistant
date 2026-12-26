#!/usr/bin/env bash
# A maintainer approves one write that agent-pr-ready blocks: lets a sandbox write on one pull
# request that is not labelled ready-for-review. It is a Kyverno PolicyException, so it is
# reviewable, auditable and GitOps-friendly. Revoke with: approve.sh --revoke REPO NUMBER
#   approve.sh [--sandbox NAME] REPO NUMBER
set -euo pipefail
cd "$(dirname "$0")"
SANDBOX=assistant-maint REVOKE=0
while [ $# -gt 0 ]; do
  case "$1" in
    --sandbox) SANDBOX="$2"; shift 2 ;;
    --revoke) REVOKE=1; shift ;;
    *) break ;;
  esac
done
REPO="${1:?usage: approve.sh [--sandbox NAME] [--revoke] OWNER/REPO NUMBER}" NUMBER="${2:?missing NUMBER}"
NAME="$(printf '%s-%s' "${REPO//\//-}" "$NUMBER" | tr '[:upper:]_.' '[:lower:]--')"
export SANDBOX REPO NUMBER NAME
if [ "$REVOKE" = 1 ]; then
  kubectl --context kind-kyverno-agents -n agents delete policyexception "approve-$SANDBOX-$NAME"
else
  envsubst < exceptions/approve.yaml.tmpl | kubectl --context kind-kyverno-agents apply -f -
fi
