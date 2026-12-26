---
name: cluster
description: "Reproduce Kubernetes API and Kyverno admission webhook issues and run API-only Chainsaw tests inside the sandbox."
version: 0.1.0
license: Apache-2.0
platforms: [linux]
---

# Test admission in the sandbox

Use `kyverno test` for offline policy tests. Use this skill when a reproduction needs a Kubernetes API.
Never request a host kubeconfig or Docker socket. Pods never run here. Report scheduling, workloads,
networking, node behavior, background controllers and multi-cluster behavior as unverified.

1. Follow the workspace skill. Run `assistant-workspace kyverno/kyverno` and check out the revision
   to test. For Chainsaw also run `assistant-workspace kyverno/policies`. Stop if setup fails.
2. Run `source /sandbox/.toolchains/env.sh` then `kyverno-cluster up`. Allow time for the first Go build.
   If a session already exists, leave it intact unless the user wants it removed.
3. Run `kyverno-cluster test` for the deny/allow smoke test. For a trusted API-only Chainsaw case run
   `kyverno-cluster test /sandbox/policies/best-practices-vpol/require-labels/.chainsaw-test`.
   Inspect the test first. For manual cases use `kyverno-cluster kubectl get validatingwebhookconfigurations`
   and other kubectl arguments. Check that denials name the expected policy. Connection failures do not count.
4. Record the revision, commands, results and limitations. Run `kyverno-cluster down` to remove the
   session you started, even if a test failed. Restart after code changes to rebuild.
