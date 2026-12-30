package run

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kyverno/assistant/internal/runtime"
)

func (s *session) sandboxLifecycle(ctx context.Context) error {
	s.step("4. Sandbox")
	if s.flags.Upgrade && s.listed(ctx) {
		if runtime.SandboxStopped(s.os.SandboxList(ctx), s.sandbox) {
			_ = s.os.SandboxStart(ctx, s.sandbox)
			for i := 0; i < 60; i++ {
				if runtime.SandboxReady(s.os.SandboxList(ctx), s.sandbox) {
					break
				}
				s.h.sleep(2 * time.Second)
			}
		}
		dir, err := os.MkdirTemp("", "kai-upgrade-")
		if err != nil {
			return err
		}
		_ = os.Chmod(dir, 0o700)
		s.backup = dir
		s.info("saving your state from '" + s.sandbox + "' before recreating it...")
		if err := s.saveState(ctx, dir); err != nil {
			s.fail("could not save the state, so the sandbox was left alone")
			_ = os.RemoveAll(dir)
			s.backup = ""
			return fmt.Errorf("could not save the state, so the sandbox was left alone")
		}
		s.pass("state saved")
		s.os.SandboxDelete(ctx, s.sandbox)
		for i := 0; i < 60; i++ {
			if !s.listed(ctx) {
				break
			}
			s.h.sleep(2 * time.Second)
		}
		if s.listed(ctx) {
			msg := "the old sandbox did not go away; your state is saved in " + dir
			s.fail(msg)
			return fmt.Errorf("%s", msg)
		}
	}

	var logPath string
	if s.listed(ctx) {
		if runtime.SandboxStopped(s.os.SandboxList(ctx), s.sandbox) {
			if err := s.os.SandboxStart(ctx, s.sandbox); err == nil {
				s.info("started '" + s.sandbox + "'")
			}
		}
	} else {
		log, err := os.CreateTemp("", "kai-create-")
		if err != nil {
			return err
		}
		logPath = log.Name()
		s.info("creating '" + s.sandbox + "' (the first start can take a few minutes)...")
		providers := []string{s.prof.Provider}
		if s.flags.Push {
			providers = append(providers, pushProvider)
		}
		if s.prof.Kind == "maintainer" && s.os.ProviderExists(ctx, slackProvider) {
			providers = append(providers, slackProvider)
		}
		for _, p := range []string{"anthropic", "openai", "nvidia"} {
			if s.os.ProviderExists(ctx, "assistant-"+p) {
				providers = append(providers, "assistant-"+p)
			}
		}
		if err := s.os.SandboxCreate(ctx, log, s.sandbox, s.image, s.policy, providers, s.prof.Kind); err != nil {
			_ = log.Close()
			return err
		}
		_ = log.Close()
	}

	ready := false
	for i := 0; i < 150; i++ {
		if runtime.SandboxReady(s.os.SandboxList(ctx), s.sandbox) {
			ready = true
			break
		}
		s.h.sleep(2 * time.Second)
	}
	if !ready {
		s.fail("sandbox '" + s.sandbox + "' did not become Ready")
		got := s.os.SandboxGet(ctx, s.sandbox)
		for i, line := range strings.Split(got, "\n") {
			if i >= 15 {
				break
			}
			fmt.Fprintf(s.h.stderr(), "    %s\n", line)
		}
		if logPath != "" {
			if b, err := os.ReadFile(logPath); err == nil && len(b) > 0 {
				lines := strings.Split(strings.TrimSpace(string(b)), "\n")
				if len(lines) > 15 {
					lines = lines[len(lines)-15:]
				}
				for _, line := range lines {
					fmt.Fprintf(s.h.stderr(), "    %s\n", line)
				}
			}
		}
		s.info("to retry from scratch: openshell sandbox delete " + s.sandbox + ", then re-run")
		return fmt.Errorf("sandbox '%s' did not become Ready", s.sandbox)
	}
	if logPath != "" {
		_ = os.Remove(logPath)
	}
	if err := s.os.PolicySet(ctx, s.policy, s.sandbox); err == nil {
		s.pass("policy applied")
	} else {
		s.info("could not re-apply the policy; the one from creation stays in force")
	}
	for _, p := range s.flags.Providers {
		s.os.ProviderAttach(ctx, s.sandbox, "assistant-"+p)
	}
	if s.flags.Push {
		s.os.ProviderAttach(ctx, s.sandbox, pushProvider)
	}
	s.pass("sandbox '" + s.sandbox + "' is ready")
	s.readyRow("Sandbox", s.sandbox+" ("+s.prof.Kind+")")
	return nil
}

func (s *session) afterReady(ctx context.Context) error {
	if s.prof.Kind == "maintainer" && s.os.ProviderExists(ctx, slackProvider) {
		if !s.os.SandboxProviderListed(ctx, s.sandbox, slackProvider) {
			s.os.ProviderAttach(ctx, s.sandbox, slackProvider)
		}
		if s.digest {
			s.sandboxEnvSet(ctx, "SLACK_HOME_CHANNEL="+s.slackCh, "SLACK_DIGEST_TIME="+s.slackAt, "SLACK_DIGEST_TZ="+s.slackTZ)
			s.pass("digest on weekdays at " + s.slackAt + " (" + s.slackTZ + "), to " + s.slackCh)
		}
		at, _ := s.os.Exec(ctx, s.sandbox, "sh", "-c", "sed -n 's/^SLACK_DIGEST_TIME=//p' /opt/hermes-home/.hermes/profiles/"+s.prof.Hermes+"/.env")
		tz, _ := s.os.Exec(ctx, s.sandbox, "sh", "-c", "sed -n 's/^SLACK_DIGEST_TZ=//p' /opt/hermes-home/.hermes/profiles/"+s.prof.Hermes+"/.env")
		at, tz = strings.TrimSpace(at), strings.TrimSpace(tz)
		if at != "" {
			s.readyRow("Digest", "weekdays "+at+" ("+tz+"), in Slack")
		}
		_, gwErr := s.os.Exec(ctx, s.sandbox, "sh", "-c", `pgrep -f "[g]ateway run"`)
		if s.digest || gwErr != nil {
			_, _ = s.os.Exec(ctx, s.sandbox, "sh", "-c", `setsid nohup kyverno-digest --restart >> /tmp/gateway.log 2>&1 < /dev/null &`)
		}
	}
	if s.prof.Kind == "maintainer" {
		if _, err := s.os.Exec(ctx, s.sandbox, "pgrep", "-f", "dashboard --isolated"); err == nil {
			if !s.os.ForwardListed(ctx, s.sandbox, s.dashPort) {
				if err := s.os.ForwardStart(ctx, s.dashPort, s.sandbox); err != nil {
					s.info("could not forward port " + s.dashPort + " (is it in use?); set ASSISTANT_DASHBOARD_PORT to another one")
				}
			}
			s.readyRow("Dashboard", "http://127.0.0.1:"+s.dashPort+"/maintainer?profile="+s.prof.Hermes)
		} else {
			s.info("note: this sandbox was made before the dashboard existed; run with --upgrade to get it")
		}
	}
	if s.backup != "" {
		s.info("restoring your state...")
		if err := s.restoreState(ctx, s.backup); err != nil {
			s.fail("could not restore the state; the saved copy is still in " + s.backup + " (it holds your Copilot token: delete it when done)")
			return fmt.Errorf("could not restore the state; the saved copy is still in %s (it holds your Copilot token: delete it when done)", s.backup)
		}
		_ = os.RemoveAll(s.backup)
		s.backup = ""
		s.pass("state restored")
	}
	return nil
}

func (s *session) attach(ctx context.Context) error {
	s.step("5. Assistant")
	s.readyBox()
	var extra []string
	if s.repo == "" {
		s.repoFromInstance(ctx)
	}
	if s.repo != "" {
		extra = append(extra, "--repo", s.repo)
	}
	if s.login != "" {
		extra = append(extra, "--login", s.login)
	}
	if s.flags.NoAttach {
		s.pass("ready (not opening the chat: --no-attach)")
		return nil
	}
	return s.os.Attach(ctx, s.sandbox, s.prof.Kind, extra)
}

func (s *session) saveState(ctx context.Context, dest string) error {
	cmd := "cd /opt/hermes-home/.hermes/profiles/" + s.prof.Hermes + " && tar -cf /sandbox/kyverno-state.tar $(ls -d " + stateFiles + " 2>/dev/null)"
	if _, err := s.os.Exec(ctx, s.sandbox, "sh", "-c", cmd); err != nil {
		return err
	}
	if err := s.os.Download(ctx, s.sandbox, "/sandbox/kyverno-state.tar", dest+"/"); err != nil {
		return err
	}
	st, err := os.Stat(filepath.Join(dest, "kyverno-state.tar"))
	if err != nil || st.Size() == 0 {
		return fmt.Errorf("empty state")
	}
	return s.saveWorkspace(ctx, dest)
}

func (s *session) saveWorkspace(ctx context.Context, dest string) error {
	skip := "--exclude=.toolchains"
	if s.flags.KeepCaches {
		skip = ""
	}
	cmd := "tar -cf /sandbox/assistant-workspace.tar -C /sandbox " + skip + " --exclude=./assistant-workspace.tar --exclude=./kyverno-state.tar --exclude=./restore-state.sh ."
	if _, err := s.os.Exec(ctx, s.sandbox, "sh", "-c", cmd); err != nil {
		return err
	}
	if err := s.os.Download(ctx, s.sandbox, "/sandbox/assistant-workspace.tar", dest+"/"); err != nil {
		return err
	}
	s.info("workspace saved")
	return nil
}

func (s *session) restoreState(ctx context.Context, src string) error {
	if err := s.os.Upload(ctx, s.sandbox, filepath.Join(src, "kyverno-state.tar"), "/sandbox/"); err != nil {
		return err
	}
	if err := s.os.Upload(ctx, s.sandbox, filepath.Join(s.workDir, "restore-state.sh"), "/sandbox/"); err != nil {
		return err
	}
	if _, err := s.os.Exec(ctx, s.sandbox, "bash", "/sandbox/restore-state.sh", s.prof.Hermes); err != nil {
		return err
	}
	ws := filepath.Join(src, "assistant-workspace.tar")
	if st, err := os.Stat(ws); err == nil && st.Size() > 0 {
		if err := s.os.Upload(ctx, s.sandbox, ws, "/sandbox/"); err != nil {
			return err
		}
		if _, err := s.os.Exec(ctx, s.sandbox, "sh", "-c", "cd /sandbox && tar -xf assistant-workspace.tar && rm -f assistant-workspace.tar"); err != nil {
			return err
		}
		s.info("workspace restored")
	}
	return nil
}
