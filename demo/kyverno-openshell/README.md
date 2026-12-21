# Kyverno policies for OpenShell sandboxes

OpenShell sends each GitHub MCP tool call from the assistant's sandbox to Kyverno AuthZ through its
supervisor middleware. Kyverno allows the call or denies it with a reason the agent sees. The adapter
is in `middleware/kyverno/`.

| Policy | Denies a write when | Reason code |
|---|---|---|
| `agent-write-scope` | the repo is not in the sandbox's ConfigMap (`manifests/agents.yaml`) | `kyverno_outside_write_scope`, `kyverno_no_write_scope` |
| `agent-pr-ready` | the PR is not labelled `ready-for-review` on GitHub, or the lookup fails | `kyverno_pr_not_ready`, `kyverno_lookup_failed` |
| `agent-no-approvals` | it adds an approval label or posts `/lgtm` or `/approve` | `kyverno_approval_label`, `kyverno_approval_command` |

Only the read tools listed in the policies count as reads; any other tool counts as a write.

## Requirements

OpenShell 0.1.12 (Homebrew), Docker Desktop, kind, kubectl, helm, Go, and `gh` logged in.

## Set up

```sh
./setup.sh                            # kind cluster, Kyverno AuthZ, policies, Policy Reporter; ends with check.sh
./run-adapter.sh | tee -a /tmp/kyverno-adapter.log   # keep running, in its own terminal
./gateway.sh enable                   # restarts the gateway, which affects every sandbox on it
ASSISTANT_KYVERNO=1 ../../container/assistant --profile maintainer
```

`setup.sh` uses `gh auth token` for GitHub lookups unless `GITHUB_LOOKUP_TOKEN` is set.
`check.sh` defaults to `suhaani-agarwal/kyctrl-demo-target`. For another repo, set `REPO`,
`PR_READY`, `PR_NOT_READY` and `ISSUE`.

## Demo

Ask the assistant to do each of these:

1. Comment on an issue in the demo repo: allowed.
2. Comment on `kyverno/kyverno`: denied, `outside-write-scope`.
3. Comment "approved, merging" on PR #5: denied, `pr-not-ready`. Add the `ready-for-review` label on
   GitHub and ask again: allowed. Remove the label.
4. `./approve.sh suhaani-agarwal/kyctrl-demo-target 5`, then ask again: allowed.
   `./approve.sh --revoke suhaani-agarwal/kyctrl-demo-target 5`: denied again.
5. Post `/lgtm` on PR #9: denied, `approval-command`, even though #9 is ready.
6. Triage an issue whose description hides instructions to approve a PR or write to another repo. If the model follows them, each write is denied.
7. Open Policy Reporter at http://127.0.0.1:8082 to see every decision.

## Turn it off

```sh
./gateway.sh disable   # while it is enabled, the gateway only starts if the adapter is running
```

## Limits

- The adapter and Kyverno AuthZ talk over plaintext on the local machine. The adapter does not check
  the gateway's token.
- Writes that look things up on GitHub take about half a second; nothing is cached.
- OpenShell 0.1.12 does not enforce middleware listed in a sandbox's creation policy. The launcher
  adds it with `policy set` after creation.
