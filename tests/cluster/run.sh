#!/bin/bash
# Opt-in end-to-end checks in a fresh assistant sandbox with the workspace tools loaded.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
work=/tmp/kyverno-cluster-$UID/session
export KUBECONFIG=/tmp/unused-cluster-config-$$
[ ! -e "$work" ] || { echo 'Use a fresh sandbox' >&2; exit 1; }
if kyverno-cluster test; then exit 1; fi
kyverno-cluster up
trap 'kyverno-cluster down' EXIT
if kyverno-cluster up; then exit 1; fi
kyverno-cluster test
kyverno-cluster kubectl get --raw=/readyz
echo
if [ "${TEST_BUILD:-}" = 1 ]; then
  cd /sandbox/kyverno
  CGO_ENABLED=0 python3 -I "$here/rebuild.py" "$work/rebuilt" \
    "$(cat "$work/etcd.pid")" "$(cat "$work/kube-apiserver.pid")" "$(cat "$work/kyverno.pid")"
  kyverno-cluster test
fi
if [ -n "${EXPECT_WEBHOOK_TIMEOUT:-}" ]; then
  kyverno-cluster kubectl create -f "$here/webhook-timeout.yaml"
  hook=validatingwebhookconfiguration/kyverno-resource-validating-webhook-cfg
  field='{.webhooks[?(@.name=="vpol.validate.kyverno.svc-ignore")].timeoutSeconds}'
  kyverno-cluster kubectl wait --for="jsonpath=$field" "$hook" --timeout=60s
  actual="$(kyverno-cluster kubectl get "$hook" -o "jsonpath=$field")"
  echo "Webhook timeout requested 1s, observed ${actual}s, expected ${EXPECT_WEBHOOK_TIMEOUT}s"
  [ "$actual" = "$EXPECT_WEBHOOK_TIMEOUT" ]
fi
if [ "${TEST_CHAINSAW:-}" = 1 ]; then
  cd /sandbox/policies
  kyverno-cluster test best-practices-vpol/{restrict-node-port,require-labels}/.chainsaw-test
fi
kyverno-cluster down
trap - EXIT
kyverno-cluster down
test ! -e "$work"
test ! -e "$KUBECONFIG"
if kyverno-cluster kubectl get namespaces; then exit 1; fi
echo 'Cluster checks passed'
