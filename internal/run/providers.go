package run

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (s *session) repoFromInstance(ctx context.Context) {
	if s.repo != "" || !s.listed(ctx) {
		return
	}
	out, err := s.os.Exec(ctx, s.sandbox, "sh", "-c",
		"grep -E '^ASSISTANT_REPO=' /opt/hermes-home/.hermes/profiles/"+s.prof.Hermes+"/.env 2>/dev/null | head -n 1 | cut -d= -f2-")
	if err != nil {
		return
	}
	out = strings.TrimSpace(out)
	if validRepo(out) {
		s.repo = out
	}
}

func (s *session) push(ctx context.Context) error {
	if s.flags.NoPush {
		if s.listed(ctx) {
			s.os.ProviderDetach(ctx, s.sandbox, pushProvider)
		}
		s.os.ProviderDelete(ctx, pushProvider)
		s.os.ProfileDelete(ctx, pushProvider)
		s.pass("the assistant can no longer push")
	}
	if !s.flags.Push {
		return nil
	}
	s.step("3b. Pushing to your fork")
	pushToken := ""
	if !s.os.ProviderExists(ctx, pushProvider) {
		s.info("This lets the assistant run git push to branches of YOUR forks, and nowhere else: OpenShell refuses any other")
		s.info("repository, and a hook refuses force pushes and pushes to main. The token stays in OpenShell.")
		if _, err := s.h.Runner.LookPath("gh"); err == nil {
			env := withoutEnv(s.h.environ(), "GH_TOKEN", "GITHUB_TOKEN")
			tok, err := s.h.outputEnv(ctx, env, "gh", "auth", "token", "--hostname", "github.com")
			if err == nil && tok != "" {
				pushToken = tok
				s.pass("using your gh sign-in (it can write to repositories you can write to; the network rule is what limits it)")
			}
		}
		if pushToken == "" {
			s.info("Paste a fine-grained token of your own account with Contents: Read and write on your fork.")
			if s.h.Prompt != nil {
				pushToken, _ = s.h.Prompt.ReadSecret("GitHub token")
			}
		}
		if pushToken == "" {
			s.fail("no token for pushing")
			return fmt.Errorf("no token for pushing")
		}
	}
	pushLogin := s.h.getenv("ASSISTANT_PUSH_LOGIN")
	if pushLogin == "" && pushToken != "" {
		pushLogin = s.tokenLogin(ctx, pushToken)
	}
	if pushLogin == "" {
		pushLogin = s.login
	}
	if pushLogin == "" {
		if _, err := s.h.Runner.LookPath("gh"); err == nil {
			pushLogin, _ = s.h.output(ctx, "gh", "api", "user", "--jq", ".login")
		}
	}
	if pushLogin == "" && s.h.Prompt != nil && s.h.Prompt.IsTerminal() {
		pushLogin, _ = s.h.Prompt.ReadLine("  Your GitHub username (whose forks it may push to): ")
	}
	if pushLogin == "" {
		s.fail("could not tell whose forks to allow: set ASSISTANT_PUSH_LOGIN to your GitHub username")
		return fmt.Errorf("could not tell whose forks to allow: set ASSISTANT_PUSH_LOGIN to your GitHub username")
	}
	s.repoFromInstance(ctx)
	pushReposEnv := s.h.getenv("ASSISTANT_PUSH_REPOS")
	if pushReposEnv == "" && s.repo == "" {
		s.fail("do not know which forks to allow: set ASSISTANT_REPO (owner/repo) or ASSISTANT_PUSH_REPOS (repository names, space-separated)")
		return fmt.Errorf("do not know which forks to allow: set ASSISTANT_REPO (owner/repo) or ASSISTANT_PUSH_REPOS (repository names, space-separated)")
	}
	names := strings.Fields(pushReposEnv)
	if len(names) == 0 {
		_, repo, _ := strings.Cut(s.repo, "/")
		names = []string{repo}
	}
	var pushRepos []string
	for _, r := range names {
		full := pushLogin + "/" + r
		if !validRepo(full) {
			s.fail("'" + r + "' is not a repository name")
			return fmt.Errorf("'%s' is not a repository name", r)
		}
		pushRepos = append(pushRepos, full)
	}
	if s.prof.Kind == "maintainer" && s.repo != "" {
		pushRepos = append(pushRepos, s.repo)
	}
	file := filepath.Join(s.workDir, "git-push.yaml")
	if err := os.WriteFile(file, []byte(gitPushProfile(pushLogin, pushRepos)), 0o644); err != nil {
		return err
	}
	if err := s.os.SyncProfile(ctx, file, pushProvider); err != nil {
		s.fail("could not register the push profile")
		return fmt.Errorf("could not register the push profile")
	}
	if pushToken != "" {
		env := withEnv(s.h.environ(), "GIT_PUSH_TOKEN="+pushToken)
		out, err := s.os.ProviderCreate(ctx, env, pushProvider, "GIT_PUSH_TOKEN")
		if err != nil {
			s.fail("could not store the push token in OpenShell")
			if out != "" {
				fmt.Fprintln(s.h.stderr(), indentLines(out))
			}
			return fmt.Errorf("could not store the push token in OpenShell")
		}
	}
	s.pass("pushes allowed to " + strings.Join(pushRepos, " ") + " only")
	return nil
}

func gitPushProfile(login string, repos []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `id: assistant-git-push
display_name: assistant git push
description: Lets the sandbox push branches to %s's own forks (and a maintainer's own repository), and nowhere else
category: source_control
credentials:
  - name: push_token
    description: GitHub token that can push to your fork (the gh sign-in's token, or a fine-grained token with Contents write on it)
    env_vars: [GIT_PUSH_TOKEN]
    required: true
    auth_style: basic
    header_name: authorization
discovery:
  credentials: [push_token]
endpoints:
  - host: github.com
    port: 443
    protocol: rest
    enforcement: enforce
    rules:
`, login)
	for _, t := range repos {
		for _, suffix := range []string{"", ".git"} {
			fmt.Fprintf(&b, "      - allow: { method: GET, path: \"/%s%s/info/refs\" }\n", t, suffix)
			fmt.Fprintf(&b, "      - allow: { method: POST, path: \"/%s%s/git-receive-pack\" }\n", t, suffix)
		}
	}
	b.WriteString(`binaries:
  - /usr/bin/git
  - /usr/lib/git-core/git-remote-http
  - /usr/lib/git-core/git-remote-https
`)
	return b.String()
}

func (s *session) slack(ctx context.Context) error {
	if s.flags.NoSlack {
		if s.listed(ctx) {
			s.os.ProviderDetach(ctx, s.sandbox, slackProvider)
			_, _ = s.os.Exec(ctx, s.sandbox, "sh", "-c", `pkill -f "[k]yverno-digest"; pkill -f "[g]ateway run"; true`)
			s.sandboxEnvSet(ctx, "SLACK_HOME_CHANNEL=", "SLACK_DIGEST_TIME=", "SLACK_DIGEST_TZ=")
		}
		s.os.ProviderDelete(ctx, slackProvider)
		s.os.ProfileDelete(ctx, slackProvider)
		s.pass("the Slack digest is off")
	}
	if s.prof.Kind == "maintainer" && !s.flags.NoSlack {
		if s.flags.Slack {
			s.digest = true
		} else if !s.listed(ctx) && !s.os.ProviderExists(ctx, slackProvider) && s.h.Prompt != nil && s.h.Prompt.IsTerminal() && s.h.getenv("ASSISTANT_SKIP_SLACK") == "" {
			reply, _ := s.h.Prompt.ReadLine("  Post a daily review digest to Slack? You can add it later with --slack. [y/N]: ")
			switch reply {
			case "y", "Y", "yes", "YES":
				s.digest = true
			}
		}
	}
	if !s.digest {
		return nil
	}
	s.step("3c. Review digest in Slack")
	if err := s.os.SyncProfile(ctx, filepath.Join(s.workDir, "providers", "slack.yaml"), slackProvider); err != nil {
		s.fail("could not register the Slack provider profile (container/providers/slack.yaml)")
		return fmt.Errorf("could not register the Slack provider profile (container/providers/slack.yaml)")
	}
	if err := s.acquireSlack(ctx); err != nil {
		return err
	}
	if s.slackTok != "" {
		env := withEnv(s.h.environ(), "SLACK_BOT_TOKEN="+s.slackTok)
		if _, err := s.os.ProviderCreate(ctx, env, slackProvider, "SLACK_BOT_TOKEN"); err != nil {
			s.fail("could not store the Slack token in OpenShell")
			return fmt.Errorf("could not store the Slack token in OpenShell")
		}
		s.slackTok = ""
		s.pass("Slack token stored in OpenShell")
	}
	return nil
}

func (s *session) acquireSlack(ctx context.Context) error {
	if !s.os.ProviderExists(ctx, slackProvider) {
		s.slackTok = s.h.getenv("ASSISTANT_SLACK_TOKEN")
		if s.slackTok == "" && s.h.Prompt != nil {
			s.info("The assistant will post a short review digest on weekdays. It needs a Slack bot token (about two minutes):")
			s.slackTok, _ = s.h.Prompt.ReadSecret("Slack bot token")
		}
		if s.slackTok == "" {
			s.fail("no Slack token entered (this step needs a terminal to ask for it)")
			return fmt.Errorf("no Slack token entered (this step needs a terminal to ask for it)")
		}
		if err := s.checkSlackToken(ctx, s.slackTok); err != nil {
			return err
		}
	}
	s.slackCh = s.h.getenv("ASSISTANT_SLACK_CHANNEL")
	if s.slackCh == "" && s.h.Prompt != nil {
		s.slackCh, _ = s.h.Prompt.ReadLine("  Member or channel ID: ")
	}
	ok, _ := regexpMatch(`^[CDGUW][A-Z0-9]{7,}$`, s.slackCh)
	if !ok {
		msg := "'" + s.slackCh + "' is not a Slack member or channel ID (it starts with U, W, C, G or D)"
		s.fail(msg)
		return fmt.Errorf("%s", msg)
	}
	s.slackAt = s.h.getenv("ASSISTANT_SLACK_TIME")
	if s.slackAt == "" && s.h.Prompt != nil {
		s.slackAt, _ = s.h.Prompt.ReadLine("  What time, on weekdays, in your time zone? [09:00]: ")
		if s.slackAt == "" {
			s.slackAt = "09:00"
		}
	}
	if s.slackAt == "" {
		s.slackAt = "09:00"
	}
	ok, _ = regexpMatch(`^([01][0-9]|2[0-3]):[0-5][0-9]$`, s.slackAt)
	if !ok {
		msg := "'" + s.slackAt + "' is not a time like 09:00 (24 hours)"
		s.fail(msg)
		return fmt.Errorf("%s", msg)
	}
	s.slackTZ = slackTZ()
	return nil
}

func (s *session) checkSlackToken(ctx context.Context, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://slack.com/api/auth.test", nil)
	if err != nil {
		s.info("could not check the token with Slack — continuing")
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.h.http().Do(req)
	if err != nil {
		s.info("could not check the token with Slack — continuing")
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		s.info("could not check the token with Slack — continuing")
		return nil
	}
	var parsed struct {
		OK    *bool  `json:"ok"`
		Error string `json:"error"`
		Team  string `json:"team"`
	}
	if json.Unmarshal(body, &parsed) != nil || parsed.OK == nil {
		text := string(body)
		switch {
		case strings.Contains(text, `"ok":true`):
			s.pass("Slack accepts the token")
		case strings.Contains(text, `"ok":false`):
			s.fail("Slack rejected the token: ")
			return msgError("Slack rejected the token")
		default:
			s.info("could not check the token with Slack — continuing")
		}
		return nil
	}
	if *parsed.OK {
		msg := "Slack accepts the token"
		if parsed.Team != "" {
			msg += " (workspace: " + parsed.Team + ")"
		}
		s.pass(msg)
		return nil
	}
	s.fail("Slack rejected the token: " + parsed.Error)
	return msgError("Slack rejected the token: " + parsed.Error)
}

func slackTZ() string {
	if dest, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(dest, "zoneinfo/"); i >= 0 {
			z := dest[i+len("zoneinfo/"):]
			if z != "" {
				return z
			}
		}
	}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		z := strings.TrimSpace(string(b))
		if z != "" {
			return z
		}
	}
	return "UTC"
}

func (s *session) sandboxEnvSet(ctx context.Context, kv ...string) {
	args := []string{"sh", "-c", `f=/opt/hermes-home/.hermes/profiles/$1/.env; shift
    for kv in "$@"; do k=${kv%%=*}; { grep -v "^$k=" "$f" 2>/dev/null; echo "$kv"; } > "$f.new"; cat "$f.new" > "$f"; rm -f "$f.new"; done`, "sh", s.prof.Hermes}
	args = append(args, kv...)
	_, _ = s.os.Exec(ctx, s.sandbox, args...)
}

func (s *session) modelProviders(ctx context.Context) error {
	for _, p := range s.flags.Providers {
		envVar, ok := providerEnvVar(p)
		if !ok {
			msg := "unknown model provider '" + p + "' (use anthropic, openai or nvidia)"
			s.fail(msg)
			return fmt.Errorf("%s", msg)
		}
		id := "assistant-" + p
		if err := s.os.SyncProfile(ctx, filepath.Join(s.workDir, "providers", p+".yaml"), id); err != nil {
			s.fail("could not register the " + p + " provider profile")
			return fmt.Errorf("could not register the %s provider profile", p)
		}
		if s.os.ProviderExists(ctx, id) {
			s.pass(p + " key already stored in OpenShell")
			continue
		}
		key := ""
		if s.h.Prompt != nil {
			key, _ = s.h.Prompt.ReadSecret(p + " API key")
		}
		if key == "" {
			msg := "no " + p + " key entered (this step needs a terminal to ask for it)"
			s.fail(msg)
			return fmt.Errorf("%s", msg)
		}
		env := withEnv(s.h.environ(), envVar+"="+key)
		if _, err := s.os.ProviderCreate(ctx, env, id, envVar); err != nil {
			s.fail("could not store the " + p + " key in OpenShell")
			return fmt.Errorf("could not store the %s key in OpenShell", p)
		}
		s.pass(p + " key stored in OpenShell")
	}
	return nil
}

func regexpMatch(pat, s string) (bool, error) {
	return matchString(pat, s)
}
