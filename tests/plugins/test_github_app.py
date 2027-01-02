"""Offline tests of the maintainer launcher's GitHub App device flow."""
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

ROOT = Path(__file__).resolve().parents[2]
LAUNCHER = ROOT / "container" / "assistant"
REPO = {"id": 42, "full_name": "Acme/Tools", "private": False, "visibility": "public"}
CLIENT = "Iv1.example"
TOKEN = {"access_token": "ghu_fixture", "refresh_token": "ghr_fixture", "expires_in": 28800,
         "token_type": "bearer", "scope": ""}
DEVICE = {"device_code": "private-device-code", "user_code": "ABCD-EFGH", "interval": 5, "expires_in": 900}
PERMISSIONS = {"contents": "read", "metadata": "read", "issues": "write", "pull_requests": "write"}


class Launcher(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.secrets = self.root / "secrets.env"
        self.old_keys = ("REPO_GITHUB_TOKEN=old\nCONTRIBUTOR_REPO_GITHUB_TOKEN=other\n"
                         "GH_TOKEN=cli\nGITHUB_TOKEN=legacy\nGIT_PUSH_TOKEN=push\nOPENAI_API_KEY=model\n")
        self.secrets.write_text(self.old_keys)
        self.env = dict(HOME=tmp.name, PATH=f"{tmp.name}:/usr/bin:/bin", PYTHON=sys.executable,
                        ASSISTANT_REPO="acme/tools",
                        ASSISTANT_SECRETS_FILE=str(self.secrets), ASSISTANT_SKIP_PLATFORM_CHECK="1")
        # Only the external binaries are fakes. The launchers, including the Docker secret filtering,
        # run as shipped. Represent an existing sandbox and a pre-existing, unrelated gh credential.
        for tool, body in {
            "gh": 'touch "$HOME/gh-called"; exit 1',
            "python3": """
if [ "$2" = -c ]; then exec "$PYTHON" "$@"; fi
[ -z "$PROBE" ] || "$PYTHON" "$PROBE" refresh
test "$FAIL_LOGIN" != 1 || exit 1
echo "$5 $6 $7" > "$HOME/app-args"
echo "42 maintainer 1800000000 ghu_fixture"
""",
            "docker": """
case "$*" in
  "container inspect -f "*kyverno.github-app*) echo "${BINDING-Iv1.example_42-maintainer}" ;;
  "container inspect -f "*Running*) echo true ;;
  "exec "*ASSISTANT_REPO*) echo acme/tools ;;
  "exec -i "*)
    [ -z "$PROBE" ] || "$PYTHON" "$PROBE" inject
    cat > "$HOME/injected"; echo changed ;;
  "exec -it "*kyverno-start*) "$PYTHON" "$PROBE" chat ;;
esac""",
            "openshell": """
case "$*" in
  "sandbox list") echo NAME; echo "${SANDBOX_NAME-assistant-app} Ready" ;;
  "sandbox provider list "*) echo "${BINDING-app-Iv1.example_42-maintainer_$4} assistant-repo-github" ;;
  "sandbox provider attach "*assistant-slack*) test "$4 $5" = "assistant-app assistant-slack" && test "$6" = --wait ;;
  "provider get app-"*) test "$CREATE" != 1 ;;
  "provider get assistant-slack") test "$HAS_SLACK" = 1 ;;
  "provider get "*) exit 1 ;;
  "provider update "*|"provider create "*)
    [ -z "$PROBE" ] || "$PYTHON" "$PROBE" provider
    test "$REPO_GITHUB_TOKEN" = ghu_fixture || exit 1
    echo "$*" > "$HOME/provider" ;;
  "sandbox exec "*ASSISTANT_REPO*) echo acme/tools ;;
  "sandbox exec "*GITHUB_APP_EXPIRES_AT=*) echo "$*" > "$HOME/deadline" ;;
  "sandbox exec "*SLACK_DIGEST_TIME*) echo "08:30" ;;
  "sandbox exec "*kyverno-start*) "$PYTHON" "$PROBE" chat ;;
  "sandbox exec "*) exit 1 ;;
esac""",
        }.items():
            binary = self.root / tool
            binary.write_text("#!/bin/sh\n" + body + "\n")
            binary.chmod(0o700)

    def launch(self, *args, attach=False, **env):
        flags = [] if attach else ["--no-attach"]
        result = subprocess.run([LAUNCHER, *flags, *args], env={**self.env, **env},
                                capture_output=True, text=True, stdin=subprocess.DEVNULL, timeout=10)
        self.assertFalse((self.root / "gh-called").exists())
        self.assertNotIn("ghu_fixture", result.stdout + result.stderr)
        self.assertEqual(self.secrets.read_text(), self.old_keys)
        return result

    def test_app_is_a_maintainer_option_in_both_launchers(self):
        for flags in ([], ["--no-openshell"]):
            with self.subTest(flags=flags):
                result = self.launch(*flags, "--github-app", CLIENT, "--help")
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("--github-app", result.stdout)

    def test_rejects_incompatible_options_before_startup(self):
        for flags in (["--profile", "contributor"], ["--push-to-fork"], ["init"], ["setup"]):
            result = self.launch("--github-app", CLIENT, *flags)
            self.assertEqual(result.returncode, 2)
            self.assertIn(flags[-1], result.stderr)

    def test_relaunch_uses_the_existing_repo_without_a_prompt(self):
        for flags in ([], ["--no-openshell"]):
            with self.subTest(flags=flags):
                result = self.launch(*flags, "--github-app", CLIENT, ASSISTANT_REPO="")
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("verified for acme/tools", result.stdout)

    def test_openshell_uses_separate_provider_and_existing_policy(self):
        provider = "app-Iv1.example_42-maintainer_assistant-app"
        for create, operation in (("1", f"create --name {provider} --type assistant-repo-github"),
                                  ("0", f"update {provider} --wait")):
            result = self.launch("--github-app", CLIENT, CREATE=create)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((self.root / "provider").read_text().strip(),
                             f"provider {operation} --credential REPO_GITHUB_TOKEN")

    def test_named_instances_use_separate_logins_and_openshell_providers(self):
        for name in ("first", "second"):
            for runtime, flags in (("openshell", []), ("docker", ["--no-openshell"])):
                with self.subTest(name=name, runtime=runtime):
                    result = self.launch(*flags, "--name", name, "--github-app", CLIENT, "--reset", SANDBOX_NAME=name)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual((self.root / "app-args").read_text().strip(), f"{runtime} {name} 1")
                    if runtime == "openshell":
                        binding = f"app-{CLIENT}_42-maintainer_{name}"
                        self.assertIn(f"update {binding} --wait", (self.root / "provider").read_text())

    def test_docker_injects_only_the_app_token_and_model_key(self):
        result = self.launch("--github-app", CLIENT, "--no-openshell", "--reset")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.root / "injected").read_text(), "REPO_GITHUB_TOKEN=ghu_fixture\nOPENAI_API_KEY=model\n")

    def test_lock_failure_stops_before_sign_in(self):
        for flags in ([], ["--no-openshell"]):
            # A regular file cannot contain the lock directory.
            result = self.launch(*flags, "--github-app", CLIENT, XDG_CONFIG_HOME=str(self.secrets))
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("could not lock", result.stderr)
            self.assertFalse((self.root / "app-args").exists())

    def test_refresh_lock_covers_installation_but_not_chat(self):
        # Try a competing lock at each boundary, without relying on scheduler timing.
        probe = self.root / "probe.py"
        probe.write_text("""
import fcntl
import sys
from pathlib import Path

home = Path.home()
held = []
for path in (home / ".config/assistant/github-app").glob("*.lock"):
    with path.open("a") as file:
        try:
            fcntl.flock(file, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            held.append(path.name)
with (home / "events").open("a") as events:
    print(sys.argv[1], *held, file=events)
""")
        keys = set()
        events = self.root / "events"
        for flags, install in (([], "provider"), (["--no-openshell"], "inject")):
            for name in ("first", "second"):
                with self.subTest(install=install, name=name):
                    events.write_text("")
                    for reset in ([], ["--reset"]):
                        result = self.launch(*flags, "--name", name, "--github-app", CLIENT, *reset,
                                             SANDBOX_NAME=name, PROBE=str(probe), attach=True)
                        self.assertEqual(result.returncode, 0, result.stderr)
                    lines = events.read_text().splitlines()
                    self.assertRegex(lines[0], r"^refresh \S+$")
                    key = lines[0].split()[1]
                    self.assertNotIn(key, keys)
                    keys.add(key)
                    self.assertEqual(lines, [f"refresh {key}", f"{install} {key}", "chat"] * 2)

    def test_different_app_cannot_replace_credentials_for_the_same_repo_and_login(self):
        for flags in ([], ["--no-openshell"]):
            with self.subTest(flags=flags):
                result = self.launch(*flags, "--github-app", "Iv1.other")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("--name", result.stderr)
                self.assertFalse((self.root / "provider").exists())
                self.assertFalse((self.root / "injected").exists())

    def test_openshell_updates_an_existing_digest_without_rescheduling(self):
        result = self.launch("--github-app", CLIENT, HAS_SLACK="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        deadline = (self.root / "deadline").read_text()
        self.assertIn("GITHUB_APP_EXPIRES_AT=1800000000", deadline)
        self.assertNotIn("ghu_", deadline)
        self.assertIn("Relaunch with --no-attach before the digest", result.stdout)

    def test_docker_keeps_existing_logins_separate_without_the_flag(self):
        for profile, token in (("maintainer", "old"), ("contributor", "other")):
            result = self.launch("--no-openshell", "--profile", profile, BINDING="")
            self.assertEqual(result.returncode, 0, result.stderr)
            lines = (self.root / "injected").read_text().splitlines()
            self.assertEqual([x for x in lines if "REPO_GITHUB_TOKEN=" in x], [f"REPO_GITHUB_TOKEN={token}"])

    def test_never_falls_back_or_switches_credentials_in_place(self):
        for flags in ([], ["--no-openshell"]):
            for result in (self.launch(*flags, "--github-app", CLIENT, FAIL_LOGIN="1"),
                           self.launch(*flags, "--github-app", CLIENT, BINDING="wrong"),
                           self.launch(*flags, "--name", "assistant-app", "--profile", "maintainer")):
                self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertFalse((self.root / "provider").exists())
            self.assertFalse((self.root / "injected").exists())


class DeviceFlow(unittest.TestCase):
    def setUp(self):
        sys.path.insert(0, str(ROOT / "container"))
        self.addCleanup(sys.path.pop, 0)
        import github_app
        self.app = github_app
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.state = Path(self.directory.name)
        self.installation = {"id": 13, "repository_selection": "selected", "permissions": PERMISSIONS.copy(),
                             "account": {"login": "Acme"}, "suspended_at": None}
        self.responses = {
            "/repos/acme/tools": REPO,
            "/login/device/code": DEVICE,
            "/user": {"login": "maintainer"},
            "/user/installations": {"total_count": 1, "installations": [self.installation]},
            "/user/installations/13/repositories": {"total_count": 1, "repositories": [REPO]},
        }
        self.grants = [TOKEN]
        self.requests = []
        self.err = io.StringIO()
        for p in (patch.dict(os.environ, XDG_CONFIG_HOME=self.directory.name),
                  patch.object(github_app.HTTP, "open", side_effect=self.exchange),
                  patch("sys.stderr", self.err)):
            p.start()
            self.addCleanup(p.stop)

    def exchange(self, request, timeout):
        url = urlsplit(request.full_url)
        self.assertEqual(url.scheme, "https")
        self.assertGreater(timeout, 0)
        self.assertEqual(request.get_header("Accept"), "application/json")
        data = parse_qs(request.data.decode()) if request.data else {}
        self.requests.append((url.path, data))
        if url.path.startswith("/login/"):
            self.assertEqual(url.netloc, "github.com")
            self.assertEqual(data["client_id"], [CLIENT])
            self.assertNotIn("client_secret", data)
            if url.path == "/login/device/code":
                self.assertEqual(data["scope"], ["offline_access"])
        else:
            self.assertEqual(url.netloc, "api.github.com")
            expected = None if url.path.startswith("/repos/") else "Bearer " + self.access_token
            self.assertEqual(request.get_header("Authorization"), expected)
        if url.path == "/login/oauth/access_token":
            reply = self.grants.pop(0)
            if isinstance(reply, Exception):
                raise reply
            self.access_token = reply.get("access_token")
        else:
            reply = self.responses[url.path]
        return io.BytesIO(json.dumps(reply).encode())

    def login(self, reset=False, *, runtime="openshell", instance="assistant-app"):
        return self.app.authorize(CLIENT, "acme/tools", runtime, instance, reset)

    @patch("time.time", return_value=1800000000)
    @patch("time.sleep")
    def test_device_login_and_refresh(self, sleep, clock):
        self.grants = [{"error": "authorization_pending"}, {"error": "slow_down", "interval": 10}, TOKEN]
        self.assertEqual(self.login(), (42, "maintainer", 1800028800, "ghu_fixture"))
        self.assertIn("expires at", self.err.getvalue())
        self.assertIn("--no-attach", self.err.getvalue())
        self.assertEqual([call.args[0] for call in sleep.call_args_list], [5, 5, 10])
        self.assertIn("ABCD-EFGH", self.err.getvalue())
        polls = [form for path, form in self.requests if path == "/login/oauth/access_token"]
        self.assertEqual(len(polls), 3)
        for form in polls:
            self.assertNotIn("repository_id", form)
            self.assertEqual(form["device_code"], ["private-device-code"])
        self.grants = [dict(TOKEN, access_token="ghu_second", refresh_token="ghr_second")]
        self.requests.clear()
        clock.return_value += 3600
        self.assertEqual(self.login(), (42, "maintainer", 1800032400, "ghu_second"))
        self.assertEqual(self.requests[1][1], {"grant_type": ["refresh_token"], "client_id": [CLIENT],
                                              "refresh_token": ["ghr_fixture"]})
        self.assertIn("/user/installations/13/repositories", [path for path, _ in self.requests])
        files = [p for p in self.state.rglob("*") if p.is_file()]
        self.assertEqual(len(files), 1)
        self.assertEqual(files[0].stat().st_mode & 0o777, 0o600)
        self.assertEqual(files[0].read_text().strip(), "ghr_second")
        for secret in ("private-device-code", "ghu_", "ghr_"):
            self.assertNotIn(secret, self.err.getvalue())

    @patch("time.sleep")
    def test_dropped_poll_keeps_the_same_device_code(self, sleep):
        self.grants = [TimeoutError(), TOKEN]
        self.login()
        self.assertEqual(sleep.call_count, 2)
        self.assertEqual(self.err.getvalue().count("ABCD-EFGH"), 1)

    @patch("time.sleep")
    def test_installation_selects_public_repositories_including_the_default(self, _):
        selection = self.responses["/user/installations/13/repositories"]
        extra = dict(REPO, id=43, full_name="acme/policies")
        selection.update(total_count=2, repositories=[extra, REPO])
        self.login()
        self.assertIn("Selected repositories: Acme/Tools, acme/policies", self.err.getvalue())
        self.grants = [dict(TOKEN, refresh_token="ghr_rotated")]
        selection["repositories"][0] = dict(extra, private=True, visibility="private")
        with self.assertRaises(self.app.AuthError):
            self.login()
        selection["repositories"][0] = extra
        self.grants = [TOKEN]
        self.login()
        self.assertEqual([data["refresh_token"] for _, data in self.requests if "refresh_token" in data],
                         [["ghr_fixture"], ["ghr_rotated"]])
        self.assertEqual([p for p, _ in self.requests].count("/login/device/code"), 1)

    @patch("time.sleep")
    def test_only_valid_rotations_survive_a_failed_access_check(self, _):
        self.login()
        cache = next(p for p in self.state.rglob("*") if p.is_file())
        self.grants = [dict(TOKEN, refresh_token="ghr_invalid", expires_in=0),
                       dict(TOKEN, refresh_token="ghr_rotated")]
        with self.assertRaises(self.app.AuthError):
            self.login()
        self.assertEqual(cache.read_text(), "ghr_fixture")
        with patch.object(self.app, "verify_access", side_effect=TimeoutError), self.assertRaises(TimeoutError):
            self.login()
        self.assertEqual(cache.read_text(), "ghr_rotated")
        self.assertEqual(cache.stat().st_mode & 0o777, 0o600)

    @patch("time.sleep")
    def test_checks_the_entire_selection_on_login_and_refresh(self, _):
        selection = self.responses["/user/installations/13/repositories"]
        repos = [dict(REPO, id=i, full_name=f"Acme/Repo{i}") for i in range(30)]
        selection.update(total_count=30, repositories=[*repos[:29], REPO])
        self.login()
        self.grants = [TOKEN, TOKEN]
        selection.update(total_count=31)
        with self.assertRaises(self.app.AuthError):  # one entry hidden on the next page
            self.login()
        selection.update(repositories=[*repos, REPO])
        with self.assertRaises(self.app.AuthError):
            self.login()

    @patch("time.sleep")
    def test_rejects_unsafe_or_incomplete_selections_even_with_a_public_default(self, _):
        selection = self.responses["/user/installations/13/repositories"]
        extra = dict(REPO, id=43, full_name="Acme/Policies")
        for changes in (dict(private=True), dict(visibility="internal"), dict(visibility=None),
                        dict(full_name="Other/Policies")):
            with self.subTest(changes=changes):
                self.grants = [TOKEN]
                selection.update(total_count=2, repositories=[REPO, dict(extra, **changes)])
                with self.assertRaises(self.app.AuthError):
                    self.login()
                self.assertNotIn("Policies", self.err.getvalue())
        self.grants = [TOKEN]
        selection.update(total_count=2, repositories=[extra, dict(REPO, full_name="Acme/Renamed")])
        with self.assertRaises(self.app.AuthError):
            self.login()
        self.assertFalse(any(p.is_file() for p in self.state.rglob("*")))

    @patch("time.sleep")
    def test_nonpublic_target_stops_before_login(self, _):
        self.responses["/repos/acme/tools"] = dict(REPO, private=True, visibility="private")
        with self.assertRaises(self.app.AuthError):
            self.login()
        self.assertEqual(len(self.requests), 1)

    @patch("time.sleep")
    def test_refuses_broader_or_missing_installation(self, _):
        for path, changes in [
            ("/user/installations", {"total_count": 2}),
            ("/user/installations", {"installations": []}),
            ("/user/installations/13/repositories", {"total_count": 2}),
            ("/user/installations/13/repositories", {"repositories": [dict(REPO, id=99)]}),
            ("/user/installations/13/repositories", {"repositories": [dict(REPO, private=True)]}),
        ]:
            with self.subTest(changes=changes):
                self.grants = [TOKEN]
                with patch.dict(self.responses[path], changes), self.assertRaises(self.app.AuthError):
                    self.login()
                self.assertFalse(any(p.is_file() for p in self.state.rglob("*")))

    @patch("time.sleep")
    def test_rechecks_permissions_on_refresh(self, _):
        self.login()
        self.grants = [TOKEN]
        self.installation["permissions"]["contents"] = "write"
        with self.assertRaises(self.app.AuthError):
            self.login()

    @patch("time.sleep")
    def test_each_runtime_rotates_its_own_grant(self, _):
        self.grants = [TOKEN, dict(TOKEN, refresh_token="ghr_docker"), TOKEN, TOKEN]
        for _ in range(2):
            self.login()
            self.login(runtime="docker")
        self.assertEqual([data["refresh_token"] for _, data in self.requests if "refresh_token" in data],
                         [["ghr_fixture"], ["ghr_docker"]])

    @patch("time.sleep")
    def test_reset_and_refresh_are_isolated_by_instance(self, _):
        for runtime in ("openshell", "docker"):
            with self.subTest(runtime=runtime):
                self.requests.clear()
                self.grants = [dict(TOKEN, refresh_token="ghr_" + value)
                               for value in ("first", "second", "reset", "next_first", "next_second")]
                self.login(runtime=runtime, instance="first")
                self.login(runtime=runtime, instance="second")
                self.login(runtime=runtime, instance="second", reset=True)
                self.login(runtime=runtime, instance="first")
                self.login(runtime=runtime, instance="second")
                self.assertEqual([p for p, _ in self.requests].count("/login/device/code"), 3)
                self.assertEqual([d["refresh_token"] for _, d in self.requests if "refresh_token" in d],
                                 [["ghr_first"], ["ghr_reset"]])

    @patch("time.sleep")
    def test_rejects_invalid_grants(self, _):
        for changes in ({"repository_selection": "all"}, {"suspended_at": "2026-10-24"},
                        {"permissions": dict(PERMISSIONS, administration="read")},
                        {"permissions": dict(PERMISSIONS, issues="read")},
                        {"permissions": dict(PERMISSIONS, members="read")},
                        {"permissions": dict(PERMISSIONS, actions="write")}):
            with self.subTest(changes=changes):
                self.grants = [TOKEN]
                with patch.dict(self.installation, changes), self.assertRaises(self.app.AuthError):
                    self.login()

    @patch("time.sleep")
    def test_reset_and_expired_refresh_require_device_login(self, _):
        self.login()
        self.grants = [{"error": "bad_refresh_token"}, TOKEN, TOKEN]
        self.login()
        self.login(reset=True)
        self.assertEqual([p for p, _ in self.requests].count("/login/device/code"), 3)

    @patch("time.sleep")
    def test_denial_expiry_and_wrong_token_do_not_persist(self, _):
        for response in ({"error": "access_denied"}, {"error": "expired_token"},
                         dict(TOKEN, access_token="gho_wrong"), dict(TOKEN, scope="repo"),
                         dict(TOKEN, expires_in=0), dict(TOKEN, refresh_token="")):
            with self.subTest(response=response):
                self.grants = [response]
                with self.assertRaises(self.app.AuthError):
                    self.login()
                self.assertFalse(any(p.is_file() for p in self.state.rglob("*")))
