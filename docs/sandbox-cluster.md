# Testing Kyverno admission in the sandbox

[`kyverno-cluster`](../container/kyverno-cluster) runs etcd, kube-apiserver and Kyverno's admission
controller as unprivileged processes on loopback. It builds Kyverno from the checkout in
`/sandbox/kyverno` and installs that revision's CRDs. It needs no host Docker socket or kubeconfig.

Use it for admission issues and Chainsaw tests that need API objects. **Pods never run.** There are
no worker nodes or controller manager. ServiceAccount admission is disabled. Workload execution,
networking, node behavior, other Kyverno controllers and multi-cluster scenarios remain unverified.

## Run a test

Inside either assistant profile's sandbox, prepare the checkout and select the revision to test
before running `up`. For Chainsaw, also run `assistant-workspace kyverno/policies` before sourcing
the toolchain environment.

```bash
assistant-workspace kyverno/kyverno
source /sandbox/.toolchains/env.sh
kyverno-cluster up
kyverno-cluster test
kyverno-cluster kubectl get validatingwebhookconfigurations
kyverno-cluster down
```

- `up` downloads [envtest v1.36.2](https://github.com/kubernetes-sigs/controller-tools/releases/tag/envtest-v1.36.2)
  for Linux amd64 or arm64 and checks the pinned SHA-256 before extraction. The
  [sandbox policy](../container/policy.yaml) allows the dedicated downloader to GET the release
  and its redirect. Retry `up` if a download times out.
- `up` and `test` both run a smoke test. A [temporary policy](../container/cluster/require-team.yaml)
  matches Pods labeled `cluster-smoke=true`. The check verifies the webhook URL and CA bundle,
  requires a denial naming the policy for a missing `team` label, and checks that adding it succeeds
  in a server-side dry run. A failed webhook connection cannot pass the test.
- Pass directories to `test` to run trusted Chainsaw cases instead, for example
  `kyverno-cluster test /sandbox/policies/best-practices-vpol/require-labels/.chainsaw-test`.
  Chainsaw uses `--fast-namespace-deletion` because there is no namespace controller.
- `kubectl` uses the session's private kubeconfig. Logs, certificates and etcd data are under
  `/tmp/kyverno-cluster-$UID/session`. Only one session can run at a time. Run `down` to stop it
  and delete its data, including after a failed test. Restart to pick up code changes.

## Check the helper locally

With an OpenShell gateway running, use the repository root on your laptop to build the image and
upload the [integration tests](../tests/cluster/run.sh) to a disposable sandbox.

```bash
make image
openshell sandbox create --name admission-test --from assistant:dev \
  --no-auto-providers --policy container/policy.yaml --memory 3900Mi --cpu 4 --detach -- sleep infinity
openshell sandbox upload admission-test tests/cluster /sandbox/assistant/tests
openshell sandbox connect admission-test
```

Inside the sandbox, the script starts and stops its own session. Omit any of the three optional
variables to skip that check.

```bash
assistant-workspace kyverno/kyverno
assistant-workspace kyverno/policies
source /sandbox/.toolchains/env.sh
TEST_BUILD=1 TEST_CHAINSAW=1 EXPECT_WEBHOOK_TIMEOUT=1 bash /sandbox/assistant/tests/cluster/run.sh
```

- `TEST_CHAINSAW=1` runs `require-labels` and `restrict-node-port` from
  [kyverno/policies](https://github.com/kyverno/policies/tree/825e0e376350176a741a346699a35e54505a9c9e/best-practices-vpol).
- `EXPECT_WEBHOOK_TIMEOUT` checks [Kyverno #17733](https://github.com/kyverno/kyverno/issues/17733).
  With `--webhookTimeout=1`, the [ConfigMap policy](../tests/cluster/webhook-timeout.yaml) registered
  a 10-second timeout on v1.20.0 and 1 second [after the fix](https://github.com/kyverno/kyverno/pull/18899).
  Set the variable to `10` to reproduce the old behavior.
- `TEST_BUILD=1` [samples resident memory](../tests/cluster/rebuild.py) every 100 ms during a forced
  rebuild and repeats the admission check afterward.

Exit the shell and run `openshell sandbox delete admission-test` on your laptop when done.

## Docker memory

Start with **6 GiB** for Docker, following the [workspace build guidance](../container/toolchains/go.sh).
In two Linux amd64 runs with four CPUs, a 3,900 MiB limit and swap disabled, the three servers
used 606 and 665 MiB before the build. Sampled sandbox RSS peaked at 3,124 and 3,164 MiB during
`go build -a -p=2` with Go 1.27.5, cached modules and [Kyverno 3c7ecc4](https://github.com/kyverno/kyverno/tree/3c7ecc401eb36a090bcd16eda6139029ca592c9d).
Both builds completed without an out-of-memory kill. Summing RSS can count shared pages twice and
miss short peaks. These runs did not measure Docker Desktop overhead or a concurrent chat session.
