# The kai CLI

`kai` runs and manages the maintainer and contributor assistants. Homebrew also installs it as `kyverno-assistant`.

> **Preview.** `kai` ships from the first release after v0.2.4. Until then, use the one-line install in the
> [README](../README.md#get-started). `kai run` now does the launcher's work in Go. `kai init`, `kai setup` and
> `kai run --no-openshell` still use the launcher from the image for one release.

## Install

```bash
brew install kyverno/tap/kai
```

On Linux without Homebrew, or on Windows (from WSL2), download the archive for your platform from the
[releases page](https://github.com/kyverno/assistant/releases) and put `kai` on your `PATH`. To check the download,
verify the checksums file, and then the archive against it:

```bash
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github.com/kyverno/assistant/\.github/workflows/cli-release\.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
```

## Commands

| Command | What it does |
|---|---|
| `kai` or `kai run [options]` | Starts the assistant: checks Docker and OpenShell, registers tokens, creates or starts the sandbox, applies the network policy, and opens the chat. Options match the launcher: `--profile`, `--image`, `--upgrade`, `--provider`, `--reset`, `--push-to-fork`, `--slack` and the rest (`kai run --help`) |
| `kai init [owner/repo ...]` | Writes your organisation pack by asking questions. Needs `gh` and `python3` for now |
| `kai setup owner/repo` | Shows what a repository lacks and sets it up. Needs `gh` and `python3` for now |
| `kai doctor [--verify-image] [-o json]` | Checks Docker, Docker Desktop's version and memory, OpenShell and its gateway, the image, `gh` and `python3`, and says how to fix what fails. `--verify-image` also checks the image's signature with `cosign` |
| `kai version [--short] [-o json]` | Shows the versions of `kai` and of the image, and warns when they are out of step |
| `kai completion bash\|zsh\|fish\|powershell` | Prints a shell completion script. Homebrew installs it for you |

## Which image kai runs

Each `kai` release runs the image from the same release: `kai` v0.3.0 runs `ghcr.io/kyverno/assistant:v0.3.0`. To run
another image, pass `--image` or set `ASSISTANT_IMAGE`. Both come out of one release tag, so they stay in step. If you
pin an image from another minor version, `kai version` and `kai doctor` tell you which one to update.

`kai run` embeds the policy, provider profiles and restore script, and checks they stay in step with the image through
the version label. Optional defaults live in `~/.config/kai/config.yaml` (`profile`, `image`, `dashboard_port`, `runtime`).

## Build it from a clone

```bash
make cli        # bin/kai
make cli-test   # go test -race ./...
make cli-lint   # golangci-lint
```

`kai run --build` doesn't work, because the build needs a clone. In a clone, run `make run ARGS="--profile maintainer"`.
