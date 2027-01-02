#!/bin/bash
# Checks on a built image, beyond the ones the Dockerfile already runs (container/verify-image.sh): what the image does as a
# user meets it. Usage: tests/image/run.sh IMAGE   (the image must be present locally)
set -uo pipefail

IMAGE="${1:?usage: tests/image/run.sh IMAGE}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
FIXTURES="$HERE/../fixtures"
FAILED=0
ok()  { printf '  ok    %s\n' "$1"; }
bad() { printf '  FAIL  %s\n' "$1"; FAILED=1; }
check() {
  local what="$1" out; shift
  if out="$("$@" 2>&1)"; then ok "$what"; else bad "$what"; printf '%s\n' "$out" | tail -n 8 | sed 's/^/          /'; fi
}

# shellcheck disable=SC2119,SC2120  # the arguments are docker run options, and none are needed most of the time
# Run a shell snippet in the image as the sandbox user, with Hermes' Python as $PY and the profile folders set up.
inimage() {
  docker run --rm -i --entrypoint bash -e HERMES_HOME=/opt/hermes-home/.hermes -v "$FIXTURES":/fixtures:ro "$@" "$IMAGE" -s
}
# shellcheck disable=SC2016  # the snippet is expanded inside the image, not here
PRELUDE='PY="$(compgen -G "$HERMES_HOME/tools/python-*/bin/python3" | head -n 1)"; MPLUG=$HERMES_HOME/profiles/maintainer/plugins; HOOKS=/opt/kyverno/profiles'

echo "== launcher, as the installer extracts it"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
docker run --rm "$IMAGE" tar -C /opt/kyverno -c launcher | tar -x -C "$TMP"
check "the launcher is called assistant" test -x "$TMP/launcher/assistant"
check "the Docker launcher is called assistant-docker" test -x "$TMP/launcher/assistant-docker"
check "the launcher carries the GitHub App sign-in helper" test -f "$TMP/launcher/github_app.py"
check "no launcher is left under the old name" bash -c "! test -e '$TMP/launcher/kyverno' && ! test -e '$TMP/launcher/kyverno-docker'"
check "the launcher carries the CI adoption script and its templates" bash -c "test -x '$TMP/launcher/adopt-ci.sh' && test -f '$TMP/launcher/adopt-ci-templates/pr-management.json' && test -f '$TMP/launcher/adopt-ci-templates/workflows/pr-management.yaml'"
check "setup is found after an option that takes a value" bash -c "'$TMP/launcher/assistant' --image some-image setup nope 2>&1 | grep -q 'owner/repo'"
check "the installer does not take the terminal for its own script" bash -c "! grep -v '^[[:space:]]*#' '$HERE/../../install.sh' | grep -q 'exec </dev/tty'"
check "the launcher prints its help" bash -c "'$TMP/launcher/assistant' --help | grep -q -- '--profile'"
check "the provider profiles are there" bash -c "test -f '$TMP/launcher/providers/repo-github.yaml' && grep -q 'id: assistant-repo-github' '$TMP/launcher/providers/repo-github.yaml'"
check "no provider id keeps the old prefix" bash -c "! grep -rq 'id: kyverno-' '$TMP/launcher/providers'"
check "the image has no kyverno-workspace alias" docker run --rm --entrypoint sh "$IMAGE" -c '! test -e /usr/local/bin/kyverno-workspace && test -x /usr/local/bin/assistant-workspace'

echo "== both profiles are installed, with the plugins they need"
for profile in maintainer contributor; do
  check "$profile profile exists" inimage <<<"$PRELUDE; test -f \$HERMES_HOME/profiles/$profile/config.yaml"
done
check "maintainer has the dashboard plugin, and no repo-intel plugin" inimage <<<"$PRELUDE; test -f \$MPLUG/maintainer-dashboard/plugin.yaml && ! test -e \$MPLUG/repo-intel"
check "the engine's MCP server, started as the maintainer config says, lists its tools" inimage <<<"$PRELUDE
HERMES_HOME=\$HERMES_HOME/profiles/maintainer \$PY -I - <<'PYEOF'
import json, subprocess, sys
sys.path.insert(0, '/opt/hermes'); import hermes_bootstrap, yaml
s = yaml.safe_load(open('/opt/hermes-home/.hermes/profiles/maintainer/config.yaml'))['mcp_servers']['repo-intel']
msgs = [{'jsonrpc': '2.0', 'id': 1, 'method': 'initialize', 'params': {'protocolVersion': '2025-06-18'}},
        {'jsonrpc': '2.0', 'method': 'notifications/initialized'}, {'jsonrpc': '2.0', 'id': 2, 'method': 'tools/list'}]
out = subprocess.run([s['command'], *s['args']], input=''.join(json.dumps(m) + '\n' for m in msgs),
                     capture_output=True, text=True, timeout=60, env={'PATH': '/usr/bin:/bin'}).stdout.splitlines()
names = sorted(t['name'] for t in json.loads(out[1])['result']['tools'])
assert names == sorted(s['tools']['include']), names
PYEOF"
check "the engine in the image cannot be changed by the agent" docker run --rm --entrypoint sh "$IMAGE" -c '! test -w /opt/kyverno/engine/repo_engine/queue_tools.py'
check "contributor has its plugin" inimage <<<"$PRELUDE; test -f \$HERMES_HOME/profiles/contributor/plugins/contributor/plugin.yaml"

echo "== scheduled Slack digest"
check "the maintainer runs the CLI once per weekday, including a late wake-up" inimage --network none <<'EOF'
set -eu
profile=$HERMES_HOME/profiles/maintainer
touch "$profile/.kyverno-user-setup"
printf '%s\n' SLACK_HOME_CHANNEL=U00000001 SLACK_DIGEST_TIME=08:09 SLACK_DIGEST_TZ=Asia/Kolkata >> "$profile/.env"
export SLACK_BOT_TOKEN=placeholder

# Run one tick per start, with the image's real time zone data and no external requests.
date() { command date -d "$NOW UTC" "$@"; }
hermes() { echo "$*" >> /tmp/calls; }
sleep() { wait; exit 0; }
export -f date hermes sleep
tick() {
  NOW="$1" kyverno-digest
  test "$(grep -Fxc -- '-p maintainer cron run review-digest' /tmp/calls)" = "$2"
}
: > /tmp/calls
tick '2026-12-24 02:39' 0  # still signing in
echo COPILOT_GITHUB_TOKEN=placeholder >> "$profile/.env"
tick '2026-12-25 02:38' 0  # Friday, 08:08 local
tick '2026-12-25 02:39' 1
grep -Fxq -- '-p maintainer cron edit review-digest --schedule 09 08 * * 1-5 --deliver slack' /tmp/calls
grep -Fxq -- '-p maintainer cron resume review-digest' /tmp/calls
tick '2026-12-25 03:00' 1  # restart
tick '2026-12-26 02:39' 1  # Saturday
tick '2026-12-27 02:39' 1  # Sunday
tick '2026-12-28 04:40' 1  # too late
(
  flock -n 7
  tick '2026-12-29 02:39' 1  # previous run still active
) 7<> "$profile/.kyverno-digest-date"
tick '2026-12-29 03:39' 2  # woke up an hour late
! grep -q 'gateway run' /tmp/calls

# The 30-minute job must fit before expiry. Notify once, then pick up a host refresh
# during catch-up without restarting the scheduler or sending a second digest.
expiry() {
  sed -i '/^GITHUB_APP_EXPIRES_AT=/d' "$profile/.env"
  echo "GITHUB_APP_EXPIRES_AT=$(command date -d "$1 UTC" +%s)" >> "$profile/.env"
}
expiry '2026-12-30 03:09'
tick '2026-12-30 02:39' 2
tick '2026-12-30 02:42' 2
test "$(grep -c -- 'send --to slack .*--no-attach' /tmp/calls)" = 1
expiry '2026-12-30 10:42'
tick '2026-12-30 02:43' 3
tick '2026-12-30 02:44' 3
tick '2026-12-31 02:39' 3  # expired overnight
test "$(grep -c -- 'send --to slack .*--no-attach' /tmp/calls)" = 2
EOF

echo "== the organisation pack"
check "repo_pack reads the pack from the image" inimage <<<"$PRELUDE
HERMES_HOME=\$HERMES_HOME/profiles/maintainer \$PY -I - <<'PYEOF'
import importlib.util, json, sys
sys.path.insert(0, '/opt/hermes'); import hermes_bootstrap
sys.path.insert(0, '/opt/kyverno/engine')
from repo_engine import pack_tools
out = json.loads(pack_tools.handle_repo_pack({}))
assert out['success'] and out['branch_gates'], out
assert out['pack'] == '/opt/kyverno/profiles/maintainer/org/org.yaml', out['pack']
PYEOF"
check "another organisation's pack works from a file, and sequences PRs" inimage <<<"$PRELUDE
HERMES_HOME=\$HERMES_HOME/profiles/maintainer \$PY -I - <<'PYEOF'
import importlib.util, sys
sys.path.insert(0, '/opt/hermes'); import hermes_bootstrap
sys.path.insert(0, '/opt/kyverno/engine')
from repo_engine import pack, sequencer
rules = pack.load('/fixtures/other-org.yaml')
assert rules.gate.name == 'release-gate' and rules.classify('core/x.go') == 'CRITICAL'
r = sequencer.sequence([{'number': 1, 'changed_files': ['gen/out.go']}, {'number': 2, 'changed_files': ['schema/a.proto']}], 'main', rules=rules)
assert [p['pr'] for t in r['tiers'] for p in t['prs']] == [2, 1], r
PYEOF"
check "no pack means empty rules, not an error" inimage <<<"$PRELUDE
HERMES_HOME=\$HERMES_HOME/profiles/maintainer \$PY -I - <<'PYEOF'
import importlib.util, sys
sys.path.insert(0, '/opt/hermes'); import hermes_bootstrap
sys.path.insert(0, '/opt/kyverno/engine')
from repo_engine import pack
r = pack.load('/nonexistent/org.yaml')
assert r.gates == () and r.classify('anything.go') == 'STANDARD'
PYEOF"
check "the pack in the image cannot be changed by the agent" docker run --rm --entrypoint sh "$IMAGE" -c '! test -w /opt/kyverno/profiles/maintainer/org/org.yaml'

echo "== the safety hooks, inside the image"
# hook_out KIND RUNNER SCRIPT EVENT: what the hook answers for that event ($PY -I runs a Python hook, bash a shell one).
hook_out() { inimage <<<"$PRELUDE; echo '$4' | HERMES_HOME=\$HERMES_HOME/profiles/$1 $2 /opt/kyverno/profiles/$1/hooks/$3"; }
blocks() { grep -q '"action": *"block"' <<<"$(hook_out "$@")"; }
allows() { [ "$(hook_out "$@")" = '{}' ]; }
# shellcheck disable=SC2016
PYRUN='$PY -I'    # expanded inside the image
MERGE='{"tool_name":"merge_pull_request","tool_input":{}}'
triple() { echo '{"tool_name":"mnemosyne_triple_add","tool_input":{"predicate":"'"$1"'"}}'; }
check "a merge is blocked (maintainer)" blocks maintainer bash block-dangerous-tools.sh "$MERGE"
check "a merge is blocked (contributor)" blocks contributor "$PYRUN" contributor-guard.py "$MERGE"
check "the gate_* memory triples are allowed" allows maintainer bash block-mnemosyne-triples.sh "$(triple caused_gate_failure)"
check "other memory triples are blocked" blocks maintainer bash block-mnemosyne-triples.sh "$(triple likes)"
check "the terminal is blocked without the sandbox" blocks maintainer bash require-sandbox-terminal.sh '{"tool_name":"terminal","tool_input":{}}'
check "a force push is blocked" blocks maintainer "$PYRUN" git-push-guard.py '{"tool_name":"terminal","tool_input":{"command":"git push --force fork x"}}'
check "a push to the fork is allowed" allows maintainer "$PYRUN" git-push-guard.py '{"tool_name":"terminal","tool_input":{"command":"git push -u fork fix/x"}}'

echo "== state survives a new container"
VOL="assistant-check-$$"
docker volume create "$VOL" >/dev/null
# A new volume belongs to root; the sandbox user (1000) has to be able to write to it.
docker run --rm --user root --entrypoint chown -v "$VOL":/state "$IMAGE" 1000:1000 /state
check "dashboard state is written" inimage -v "$VOL":/state <<<"$PRELUDE
HERMES_HOME=/state \$PY -I - <<'PYEOF'
import importlib.util, sys
sys.path.insert(0, '/opt/hermes'); import hermes_bootstrap
d = '/opt/hermes-home/.hermes/profiles/maintainer/plugins/maintainer-dashboard'
spec = importlib.util.spec_from_file_location('md', d + '/__init__.py', submodule_search_locations=[d])
m = importlib.util.module_from_spec(spec); sys.modules['md'] = m; spec.loader.exec_module(m)
from md import store
store.update('items', {'items': [{'key': 'pr:1', 'kind': 'pr', 'number': 1, 'title': 'x', 'verdict': 'review'}]})
PYEOF"
check "and read by the next container" inimage -v "$VOL":/state <<<"$PRELUDE
test -f /state/maintainer-dashboard/state.json && grep -q 'pr:1' /state/maintainer-dashboard/state.json"
docker volume rm "$VOL" >/dev/null 2>&1

echo
if [ "$FAILED" = 0 ]; then echo "all image checks passed"; else echo "some image checks FAILED"; exit 1; fi
