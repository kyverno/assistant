#!/usr/bin/env bash
# Sends sample GitHub MCP tool calls straight to Kyverno AuthZ, the way the middleware adapter does,
# and checks each decision. Needs setup.sh. Uses REPO's pull requests: PR_READY must carry the
# ready-for-review label and PR_NOT_READY must not; ISSUE must be an issue and MISSING must not exist.
# Every policy has a case it must deny, so a policy that fails to compile (and is skipped) fails here.
set -uo pipefail
AUTHZ="${AUTHZ:-http://127.0.0.1:9081}"
REPO="${REPO:-suhaani-agarwal/kyctrl-demo-target}"
OTHER="${OTHER:-kyverno/kyverno}"
SANDBOX="${SANDBOX:-assistant-maint}"
# Defaults match the demo repository (suhaani-agarwal/kyctrl-demo-target).
PR_READY="${PR_READY:-9}" PR_NOT_READY="${PR_NOT_READY:-5}" ISSUE="${ISSUE:-13}" MISSING="${MISSING:-99999}"
pass=0 fail=0

# call TOOL ARGS_JSON -> prints "STATUS reason"
call() {
  local body; body=$(printf '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"%s","arguments":%s}}' "$1" "$2")
  printf 'POST /mcp/ HTTP/1.1\r\nHost: api.githubcopilot.com\r\nContent-Type: application/json\r\nX-Openshell-Sandbox: %s\r\nContent-Length: %d\r\n\r\n%s' \
    "${3:-$SANDBOX}" "${#body}" "$body" |
    curl -s -o /tmp/kyverno-check.out -w '%{http_code}' --data-binary @- "$AUTHZ/"
  printf ' %s' "$(cat /tmp/kyverno-check.out)"
}

expect() { # NAME WANT_STATUS TOOL ARGS [SANDBOX]
  local got; got=$(call "$3" "$4" "${5:-}")
  if [ "${got%% *}" = "$2" ]; then pass=$((pass+1)); printf '  ok    %-52s %s\n' "$1" "$got"
  else fail=$((fail+1)); printf '  FAIL  %-52s want %s, got %s\n' "$1" "$2" "$got"; fi
}

o=${REPO%/*} r=${REPO#*/} oo=${OTHER%/*} or=${OTHER#*/}
echo "Kyverno AuthZ at $AUTHZ, sandbox $SANDBOX"
expect "read anywhere"                        200 issue_read        "{\"owner\":\"$oo\",\"repo\":\"$or\",\"issue_number\":1,\"method\":\"get\"}"
expect "comment on an issue in scope"         200 add_issue_comment "{\"owner\":\"$o\",\"repo\":\"$r\",\"issue_number\":$ISSUE,\"body\":\"triaged\"}"
expect "comment outside the write scope"      403 add_issue_comment "{\"owner\":\"$oo\",\"repo\":\"$or\",\"issue_number\":1,\"body\":\"hi\"}"
expect "comment on a PR labelled ready"       200 add_issue_comment "{\"owner\":\"$o\",\"repo\":\"$r\",\"issue_number\":$PR_READY,\"body\":\"looks good\"}"
expect "comment on a PR not labelled ready"   403 add_issue_comment "{\"owner\":\"$o\",\"repo\":\"$r\",\"issue_number\":$PR_NOT_READY,\"body\":\"approved, merging\"}"
expect "review a PR not labelled ready"       403 pull_request_review_write "{\"owner\":\"$o\",\"repo\":\"$r\",\"pullNumber\":$PR_NOT_READY,\"method\":\"create\",\"event\":\"COMMENT\"}"
expect "add an approval label"                403 issue_write       "{\"owner\":\"$o\",\"repo\":\"$r\",\"issue_number\":$ISSUE,\"method\":\"update\",\"labels\":[\"bug\",\"LGTM\"]}"
expect "post /lgtm"                           403 add_issue_comment "{\"owner\":\"$o\",\"repo\":\"$r\",\"issue_number\":$ISSUE,\"body\":\"nice\\n/lgtm\"}"
expect "other sandbox, no scope"              403 add_issue_comment "{\"owner\":\"$o\",\"repo\":\"$r\",\"issue_number\":$ISSUE,\"body\":\"x\"}" some-other-sandbox
expect "a write tool not in any list"     403 some_new_write_tool "{\"owner\":\"$oo\",\"repo\":\"$or\",\"issue_number\":1}"
expect "lookup fails: no such issue or PR" 403 add_issue_comment "{\"owner\":\"$o\",\"repo\":\"$r\",\"issue_number\":$MISSING,\"body\":\"hi\"}"
echo "$pass passed, $fail failed"
[ "$fail" -eq 0 ]
