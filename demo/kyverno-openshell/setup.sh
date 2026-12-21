#!/usr/bin/env bash
# Sets up the Kyverno side of the demo in a kind cluster: Kyverno's policy CRDs, OpenReports,
# Kyverno AuthZ, the agents' scope, the GitHub lookup token, the policies and Policy Reporter.
# Safe to re-run. It does not touch OpenShell; see gateway.sh for that.
set -euo pipefail
cd "$(dirname "$0")"

KYVERNO_VERSION=v1.20.0
OPENREPORTS_VERSION=v0.2.1
POLICY_REPORTER_VERSION=3.11.2
CTX=kind-kyverno-agents
k() { kubectl --context "$CTX" "$@"; }

if ! kind get clusters 2>/dev/null | grep -qx kyverno-agents; then
  kind create cluster --config kind.yaml
fi

echo "==> CRDs: ValidatingPolicy, PolicyException ($KYVERNO_VERSION), OpenReports ($OPENREPORTS_VERSION)"
for crd in validatingpolicies policyexceptions; do
  k apply --server-side -f "https://raw.githubusercontent.com/kyverno/kyverno/$KYVERNO_VERSION/config/crds/policies.kyverno.io/policies.kyverno.io_$crd.yaml" >/dev/null
done
for crd in reports clusterreports; do
  k apply --server-side -f "https://raw.githubusercontent.com/openreports/reports-api/$OPENREPORTS_VERSION/config/crd/openreports.io_$crd.yaml" >/dev/null
done

echo "==> agents namespace and scope"
k apply -f manifests/agents.yaml >/dev/null

echo "==> GitHub lookup token (read access is enough)"
token="${GITHUB_LOOKUP_TOKEN:-$(gh auth token)}"
k -n agents create secret generic github-lookup --from-literal=token="$token" \
  --dry-run=client -o yaml | k apply -f - >/dev/null

echo "==> Kyverno AuthZ"
k apply -f manifests/kyverno-authz.yaml >/dev/null
k -n kyverno rollout status deploy/kyverno-authz --timeout=180s

echo "==> policies"
k apply -f policies/ >/dev/null

echo "==> Policy Reporter UI"
helm repo add policy-reporter https://kyverno.github.io/policy-reporter >/dev/null 2>&1 || true
helm --kube-context "$CTX" upgrade --install policy-reporter policy-reporter/policy-reporter \
  --version "$POLICY_REPORTER_VERSION" --namespace policy-reporter --create-namespace \
  --set ui.enabled=true --set ui.service.type=NodePort \
  --wait --timeout 5m >/dev/null
# The chart has no nodePort setting; pin it to the port kind.yaml maps to the Mac.
k -n policy-reporter patch svc policy-reporter-ui --type=json \
  -p '[{"op":"replace","path":"/spec/ports/0/nodePort","value":30082}]' >/dev/null

# Every policy must deny its test cases. Kyverno AuthZ skips a policy that fails to compile and
# allows what it would have denied, so a broken policy has to be caught here, not in the demo.
echo "==> checking the policies"
sleep 5 # Kyverno AuthZ picks up policy changes within a few seconds
./check.sh

echo
echo "Kyverno AuthZ:   http://127.0.0.1:9081"
echo "Policy Reporter: http://127.0.0.1:8082"
