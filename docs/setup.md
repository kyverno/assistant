# Setup details

What you need, which machines work, how to create the GitHub token, and some things to ask. The install itself is in [`getting-started.md`](getting-started.md).

## Setup, step by step

### 0. What you need

| Need | Details |
|---|---|
| **A Mac with Apple Silicon**, or Linux | Tested on Apple Silicon only. See [what runs on which machine](#what-runs-on-which-machine). |
| **[Docker Desktop](https://docs.docker.com/get-docker/) 4.60 or newer** | Must be running. Give Docker at least 4 GB of memory (Docker Desktop → Settings → Resources); an 8 GB Mac is enough. |
| **About 20 GB of free disk** | The image is about 4.2 GB. |
| **GitHub access** | The GitHub CLI (`gh`), a [fine-grained token](#1-create-a-github-token) or a [GitHub App](#github-app-sign-in). |
| **A model** | A GitHub Copilot account (the free plan works with a few models), or an Anthropic, OpenAI or NVIDIA API key. See [choosing a model](getting-started.md#choosing-a-model). |

The image includes Hermes and Python. If OpenShell is missing, the launcher installs it using OpenShell's own
installer. The optional GitHub App sign-in also needs Python 3 on your machine.

### What runs on which machine

The image is built for both chip families (Apple Silicon / arm64, and Intel / AMD, called amd64) and passes its
build-time checks on both. What decides whether the whole thing runs is Docker, OpenShell and the launcher around it.

| Your machine | Status |
|---|---|
| **Mac with Apple Silicon** | Tested: this is where everything was developed and checked, including real chats |
| **Linux, x86_64** | Checked end to end on a GitHub Linux runner (Ubuntu 24.04, kernel 6.17, Docker Engine 28): OpenShell installed, the sandbox started, the token stayed a placeholder, merges were refused by the proxy, the hooks were read-only and the dashboard answered. Not tried on a real Linux laptop. The kernel needs Landlock (Linux 5.13 or newer) |
| **Linux, arm64** | The image is built for it; the launcher has not been tried there |
| **Intel Mac** | Not supported with OpenShell (it supports macOS on Apple Silicon only). `assistant --no-openshell` needs only Docker, with less protection (not tried on Intel): see [docs/container.md](container.md#running-without-openshell) |
| **Windows** | OpenShell supports it through WSL2 (experimental); run the launcher inside WSL2. Untested |

The launcher checks your machine first and says so plainly if it is one it cannot support.

### 1. Create a GitHub token

> **Have the GitHub CLI (`gh`)?** You can skip this step. The launcher asks how to authorize GitHub. Choose **1**
> and it uses your `gh` sign-in, or opens the browser sign-in (`gh auth login`) if you are not signed in yet. Choose
> **2** to paste the fine-grained token below instead. `gh` always asks for the `repo`, `read:org` and `gist`
> scopes, so its token can act on every repository you have access to, private ones included, while the
> fine-grained one is limited to the repo you scope it to. `gh` may also offer to set up git
> credentials on your machine; you can answer No. The token is stored in OpenShell like any other, and the
> assistant still cannot merge.

Create a fine-grained personal access token scoped to the repo you will point the assistant at
(for example `kyverno/kyverno`):

| Permission | Access |
|---|---|
| Contents | Read |
| Pull requests | Read & Write |
| Issues | Read & Write |
| Checks | Read |
| Code scanning alerts | Read |
| Dependabot alerts | Read |
| Secret scanning alerts | Read |
| Organization members | Read |

Optional, for the extra tools: Organization projects (Read & Write) for project boards,
Administration (Read) for repository rulesets, Organization custom properties (Read). Tools whose
permission is missing return an error and the rest keep working.

**Do not grant Contents Write, merge, or admin scopes.** Without Contents Write, GitHub itself will not let this
token merge a pull request, which is one of the [layers that stop the assistant merging](how-it-works.md#how-it-stays-safe).
See [`docs/architecture.md`](architecture.md) for the reasoning. Keep the token handy; you paste it when the installer asks.

#### GitHub App sign-in

One GitHub App can cover several public repositories under the same owner. For example, a Kyverno
maintainer could review PRs in `kyverno/kyverno`, `kyverno/policies` and `kyverno/website` from one sandbox.
The launcher needs Python 3 and works without `gh`.

1. We recommend that the project organisation own the app. For Kyverno, an organisation owner or
   authorised app manager would [register the app](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/registering-a-github-app)
   under `kyverno` and limit installation to that account. Enable **Device Flow** and expiring user tokens.
   Webhooks can stay off.
   Grant **Contents** read and **Issues** and **Pull requests** read and write.
   Metadata is read-only. For CI and alerts the app can also read Checks, Actions, Commit statuses, Code scanning
   alerts, Dependabot alerts and Secret scanning alerts. Leave all organisation and account permissions off.
   GitHub's MCP server can list a tool even when the app lacks permission to run it.
2. Ask an organisation owner to install it with **Only select repositories**. Choose only public repositories
   that the sandbox should be able to manage. Select just one for single-repository access.
3. Get the app's public **Client ID** from its owner. No client secret, private key or personal token is needed.
   Replace the example repository and client ID below. Check the app name and permissions on GitHub before approving.

```bash
export ASSISTANT_REPO=owner/repo
assistant --github-app CLIENT_ID
```

**Check the list printed at sign-in.** `ASSISTANT_REPO` sets the default for the dashboard and digest.
The sandbox can write issues and PRs across the entire selection wherever you have permission.
The launcher verifies one active installation, its permissions and the [repositories accessible to your token](https://docs.github.com/en/rest/apps/installations#list-repositories-accessible-to-the-user-access-token)
on every launch. The list must fit in one page (1–30 repositories), include the default and contain only
public repositories under the same owner. Keep the installation public-only and relaunch after any change.
Public information elsewhere on GitHub remains readable. [Merging requires Contents write](https://docs.github.com/en/rest/pulls/pulls#merge-a-pull-request),
which the launcher refuses.

The default sandbox is `assistant-app` (`assistant-app-docker` with `--no-openshell`). Each sandbox name and
runtime has its own sign-in, even for the same app and repository. Use a different `--name` for a different
GitHub login, app or default repository. Reuse that name when you relaunch.
The launcher skips the first-run setup that uses `gh` and refuses `--push-to-fork`, which would introduce
another GitHub credential.

Each launch [rotates the token](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/refreshing-user-access-tokens)
and checks access again. If two launches target the same sandbox, the second waits until the first
finishes installing its credentials. Other sandbox names and runtimes can start independently.
The launcher keeps only the refresh token on the host in
`${XDG_CONFIG_HOME:-~/.config}/assistant/github-app/` (mode 600). OpenShell holds the access token. Plain Docker
receives the access token in memory. Add `--reset` to your launch command to sign in again for just that sandbox.

**Scheduled work requires a manual refresh.** Access normally lasts eight hours. The launcher shows the
expiry time in UTC. There is no background refresh, so unattended jobs that span token expiry are unsupported.
Rerun your launch command with `--no-attach` to refresh. Reopen a running plain Docker chat to pick up the new token.

When the OpenShell Slack digest is due, it needs more than 30 minutes of access for a full run. If the token
has expired or is too close to expiry, the scheduler sends one reminder to the configured Slack destination
and waits. Refresh within two hours of the scheduled time on the same day and it can still deliver that digest.
Otherwise it waits for the next scheduled day. Only the expiry time is shared with the scheduler.

### 2. Install, sign in, pick a model

Nothing to clone: one command pulls the image and runs the launcher. The installer's steps, the GitHub and Copilot sign-ins
(and why Copilot), choosing or switching a model, and upgrading are in [`getting-started.md`](getting-started.md#the-installer-step-by-step).

### 3. Talk to it

Just ask. For example (more in [`docs/capabilities.md`](capabilities.md)):

```
what's my PR queue
explain PR #4181
which Dependabot PRs should I review and merge?
does #4172 need anything from me right now?
which stale PRs should I close or reassign?
tell me about issue #4512
```

It reads GitHub and answers. When you ask it to act (label, comment, approve), it asks you to confirm first.
Type `/help` for the chat commands.
