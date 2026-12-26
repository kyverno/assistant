package run

import "fmt"

const (
	maintainerName   = "assistant-maint"
	contributorName  = "assistant-contrib"
	pushProvider     = "assistant-git-push"
	slackProvider    = "assistant-slack"
	openShellVersion = "v0.1.3"
	stateFiles       = ".env config.yaml .kyverno-model-chosen mnemosyne/data memories sessions maintainer-dashboard contributor-state state.db state.db-wal state.db-shm"
)

type profile struct {
	Kind, Hermes, Provider, ProviderFile, LoginVar, DefaultName string
	RepoAsk, TokenScope, TokenPasteHelp                         string
}

func selectProfile(kind string) (profile, error) {
	switch kind {
	case "maintainer":
		return profile{
			Kind: kind, Hermes: "maintainer", Provider: "assistant-repo-github", ProviderFile: "repo-github.yaml",
			LoginVar: "MAINTAINER_GITHUB_LOGIN", DefaultName: maintainerName,
			RepoAsk: "Repo to manage (owner/repo): ", TokenScope: "the assistant still cannot merge.",
			TokenPasteHelp: "Paste your fine-grained GitHub token (see README step 1).",
		}, nil
	case "contributor":
		return profile{
			Kind: kind, Hermes: "contributor", Provider: "assistant-contributor-github", ProviderFile: "repo-github-contributor.yaml",
			LoginVar: "CONTRIBUTOR_GITHUB_LOGIN", DefaultName: contributorName,
			RepoAsk: "Repo you contribute to (owner/repo): ", TokenScope: "the assistant can only read, comment, and open a PR from your fork.",
			TokenPasteHelp: "Paste a fine-grained GitHub token of your own account (public repositories, read-only, is enough to read; commenting, and opening a PR, on the repository need a token that can write there).",
		}, nil
	default:
		return profile{}, fmt.Errorf("unknown profile '%s' (maintainer or contributor)", kind)
	}
}

func chooseProfile(kind string, existing []string, term bool, prompt Prompter, info func(string)) (string, error) {
	if kind != "" {
		if kind != "maintainer" && kind != "contributor" {
			return "", fmt.Errorf("unknown profile '%s' (maintainer or contributor)", kind)
		}
		return kind, nil
	}
	hasM, hasC := false, false
	for _, n := range existing {
		if n == maintainerName {
			hasM = true
		}
		if n == contributorName {
			hasC = true
		}
	}
	if hasM && !hasC {
		info("starting the maintainer assistant, the only one you have (--profile contributor for the other)")
		return "maintainer", nil
	}
	if hasC && !hasM {
		info("starting the contributor assistant, the only one you have (--profile maintainer for the other)")
		return "contributor", nil
	}
	if !term || prompt == nil {
		info("starting the maintainer assistant (no terminal to ask on; --profile contributor for the other)")
		return "maintainer", nil
	}
	info("")
	info("Which assistant do you want?")
	info("  1) maintainer   review the PR queue of a repo you maintain")
	info("  2) contributor  find work, understand the code and get your PRs merged")
	choice, _ := prompt.ReadLine("  Choose [1]: ")
	if choice == "2" {
		return "contributor", nil
	}
	return "maintainer", nil
}
