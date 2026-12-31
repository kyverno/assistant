#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

# Keep the dry-run / GraphQL validation wrapper, then retry secondary rate limits around it.
eval "_common_gh() $(declare -f gh | tail -n +2)"

READINESS_RATE_LIMIT_THRESHOLD="${READINESS_RATE_LIMIT_THRESHOLD:-50}"
READINESS_RATE_LIMIT_MAX_RETRIES="${READINESS_RATE_LIMIT_MAX_RETRIES:-4}"
[[ "$READINESS_RATE_LIMIT_THRESHOLD" =~ ^[0-9]{1,9}$ ]] || READINESS_RATE_LIMIT_THRESHOLD=50
[[ "$READINESS_RATE_LIMIT_MAX_RETRIES" =~ ^[0-9]{1,9}$ ]] || READINESS_RATE_LIMIT_MAX_RETRIES=4
READINESS_RATE_LIMIT_THRESHOLD=$((10#$READINESS_RATE_LIMIT_THRESHOLD))
READINESS_RATE_LIMIT_MAX_RETRIES=$((10#$READINESS_RATE_LIMIT_MAX_RETRIES))

rate_limit_skip() {
  echo "GitHub API quota is unavailable or low; skipping remaining readiness work so the hourly sweep can catch up."
  exit 0
}
trap 'if [[ -f .rate-limit-exhausted ]]; then rate_limit_skip; fi' USR1

rate_limit_kind() {
  local hdrfile="$1" outfile="$2" errfile="$3" endpoint="$4" status details
  status=$(awk 'NR == 1 {print $2}' "$hdrfile")
  # Only the last JSON response can explain a paginated request failure. Earlier page data is not an error.
  details=$(jq -rs 'last | objects | [.message, (.errors[]? | objects | .type, .message)]
    | map(strings) | join("\n")' "$outfile" 2>/dev/null) || details=""
  details+=$'\n'$(cat "$errfile")
  if [[ "$details" == *RATE_LIMITED* ||
    "$details" =~ API\ rate\ limit\ (already\ )?exceeded ]]; then
    echo primary
  elif [[ "$status" == 403 || "$status" == 429 ||
    ( "$status" == 200 && "$endpoint" == graphql && "$details" == *[Ss]econdary\ rate\ limit* ) ]] &&
    grep -qiE '^x-ratelimit-remaining:[[:space:]]*0[[:space:]]*$' "$hdrfile"; then
    echo primary
  elif [[ "$status" == 429 || "$details" == *HTTP\ 429* ||
    "$details" == *[Ss]econdary\ rate\ limit* ]]; then
    echo secondary
  fi
}

retry_after_seconds() {
  local hdrfile="$1" fallback="$2" parsed jitter
  parsed=$(awk 'tolower($1) == "retry-after:" && $2 ~ /^[0-9]+$/ {print $2; exit}' "$hdrfile")
  if [[ -n "$parsed" ]]; then
    # A delay above the retry budget defers the run rather than sleeping while holding the queue.
    if [[ ${#parsed} -gt 9 ]]; then echo 301; else echo "$((10#$parsed))"; fi
    return 0
  fi
  jitter=$((RANDOM % 3))
  printf '%s\n' "$((fallback + jitter))"
}

# gh api --include writes CRLF headers, a blank line, then the body. Paginated
# responses repeat that block per page. Callers still receive body-only stdout.
split_gh_include() {
  local raw="$1" hdr="$2" body="$3" line in_headers=0 saw_http=0
  : > "$hdr"
  : > "$body"
  while IFS= read -r line || [[ -n "$line" ]]; do
    line=${line%$'\r'}
    if [[ "$line" =~ ^HTTP/[0-9.]+[[:blank:]][1-5][0-9]{2}([[:blank:]]|$) ]]; then
      saw_http=1
      in_headers=1
      printf '%s\n' "$line" > "$hdr"
      continue
    fi
    if (( in_headers )); then
      if [[ -z "$line" ]]; then
        in_headers=0
      else
        printf '%s\n' "$line" >> "$hdr"
      fi
      continue
    fi
    printf '%s\n' "$line" >> "$body"
  done < "$raw"
  if (( ! saw_http )); then
    cat "$raw" > "$body"
    : > "$hdr"
  fi
}

run_gh_once() {
  local outfile="$1" errfile="$2" hdrfile="$3"
  shift 3
  local status=0 raw a has_include=0
  local -a api_args
  if [[ "${1:-}" == "api" ]]; then
    api_args=("$@")
    for a in "${api_args[@]}"; do
      [[ "$a" == "--include" || "$a" == "-i" || "$a" == --include=* ]] && has_include=1
    done
    (( has_include )) || api_args=(api --include "${api_args[@]:1}")
    raw=$(mktemp)
    # Bypass the common GraphQL wrapper: --include prefixes headers, which would
    # fail its JSON check. Validate the split body with the same rule instead.
    command gh "${api_args[@]}" >"$raw" 2>"$errfile" || status=$?
    split_gh_include "$raw" "$hdrfile" "$outfile"
    rm -f -- "$raw"
    if [[ "$status" -eq 0 && "${2:-}" == graphql ]]; then
      if ! jq -e '(.errors == null or (.errors | length == 0)) and
        (.data | type == "object")' "$outfile" > /dev/null; then
        echo "::error::Incomplete GraphQL response" >> "$errfile"
        status=1
      fi
    fi
    return "$status"
  fi
  : > "$hdrfile"
  _common_gh "$@" >"$outfile" 2>"$errfile" || status=$?
  return "$status"
}

gh() {
  local attempt=0 status pause errfile outfile hdrfile limit
  local delay=60
  errfile=$(mktemp)
  outfile=$(mktemp)
  hdrfile=$(mktemp)
  while :; do
    status=0
    run_gh_once "$outfile" "$errfile" "$hdrfile" "$@" || status=$?
    if [[ "$status" -eq 0 ]]; then
      cat "$outfile"
      cat "$errfile" >&2
      rm -f -- "$outfile" "$errfile" "$hdrfile"
      return 0
    fi
    limit=$(rate_limit_kind "$hdrfile" "$outfile" "$errfile" "${2:-}")
    if [[ -z "$limit" ]]; then
      cat "$errfile" >&2
      cat "$outfile"
      rm -f -- "$outfile" "$errfile" "$hdrfile"
      return "$status"
    fi
    # Do not retry primary exhaustion, high-level gh commands without headers, or writes against stale state.
    if [[ "$limit" == secondary && "$1" == api && "${2:-}" != --method &&
      "${allow_secondary_retry:-true}" == true ]] &&
      (( attempt < READINESS_RATE_LIMIT_MAX_RETRIES )); then
      pause=$(retry_after_seconds "$hdrfile" "$delay")
      if (( pause <= 300 )); then
        attempt=$((attempt + 1))
        echo "GitHub secondary rate limit; retry ${attempt}/${READINESS_RATE_LIMIT_MAX_RETRIES} after ${pause}s." >&2
        sleep "$pause"
        if (( delay < 240 )); then delay=$((delay * 2)); fi
        continue
      fi
    fi
    echo "::warning::GitHub ${limit} rate limit; deferring the remaining readiness work." >&2
    : > .rate-limit-exhausted
    rm -f -- "$outfile" "$errfile" "$hdrfile"
    kill -USR1 $$ 2>/dev/null || true
    return "$status"
  done
}

ensure_rate_limit_budget() {
  local payload core graphql
  [[ -f .rate-limit-exhausted ]] && rate_limit_skip
  if ! payload=$(gh api rate_limit); then
    [[ -f .rate-limit-exhausted ]] && rate_limit_skip
    echo "::warning::Could not read GitHub API rate limit; continuing."
    return 0
  fi
  core=$(jq -r '.resources.core.remaining // .rate.remaining // empty' <<< "$payload")
  graphql=$(jq -r '.resources.graphql.remaining // empty' <<< "$payload")
  if [[ "$core" =~ ^[0-9]+$ ]] && (( core < READINESS_RATE_LIMIT_THRESHOLD )); then
    echo "REST remaining ${core} is below ${READINESS_RATE_LIMIT_THRESHOLD}."
    rate_limit_skip
  fi
  if [[ "$graphql" =~ ^[0-9]+$ ]] && (( graphql < READINESS_RATE_LIMIT_THRESHOLD )); then
    echo "GraphQL remaining ${graphql} is below ${READINESS_RATE_LIMIT_THRESHOLD}."
    rate_limit_skip
  fi
}

case "$EVENT_NAME" in
  pull_request_target)
    # Same eligibility as the sweep: non-draft, not Dependabot's (dependabot-merge-triage.yaml owns those).
    if [[ "$PR_AUTHOR" == "dependabot[bot]" ]]; then
      echo '[]' > qualifying-numbers.json
    else
      echo "[$PR_NUMBER]" > qualifying-numbers.json
    fi
    ;;
  schedule|workflow_dispatch)
    echo 'sweep' > mode.txt
    ;;
  *)
    echo "::error::Unsupported readiness event: $EVENT_NAME"
    exit 1
    ;;
esac

if [[ -f mode.txt ]]; then
  mode=sweep
else
  mode=single
  echo "Processing PR(s): $(cat qualifying-numbers.json)"
fi


if [[ "$mode" == "sweep" ]]; then
# Cheap fields only — the full payload for all ~300+ open PRs times out the GraphQL API.
query='
  query($search: String!, $after: String) {
    search(query: $search, type: ISSUE, first: 100, after: $after) {
      pageInfo { hasNextPage endCursor }
      nodes {
        ... on PullRequest {
          number
          isDraft
          closingIssuesReferences(first: 100) {
            pageInfo { hasNextPage endCursor }
            nodes { repository { nameWithOwner } milestone { title state } }
          }
        }
      }
    }
  }'
search="repo:${GITHUB_REPOSITORY} is:pr is:open draft:false -author:app/dependabot"

# milestone-pr: closes a same-repo issue with an open milestone matching the configured milestone_prefix. Only gates
# that label — every open PR found above gets a readiness check, milestone or not.
qualifies='
  [.closingIssuesReferences.nodes[]?
    | select(.repository.nameWithOwner == $repo
        and .milestone != null
        and .milestone.state == "OPEN"
        and ($prefix != "")
        and (.milestone.title | startswith($prefix)))]
  | length > 0'

echo '[]' > qualifying-numbers.json
echo '[]' > milestone-numbers.json
after=""
page=0
while :; do
  ensure_rate_limit_budget
  page=$((page + 1))
  if [[ -z "$after" ]]; then
    gh api graphql -f query="$query" -f search="$search" > response.json
  else
    gh api graphql -f query="$query" -f search="$search" -f after="$after" > response.json
  fi

  jq -e '.data.search | (.nodes | type == "array") and
    (.pageInfo.hasNextPage | type == "boolean")' response.json > /dev/null
  jq -c '[.data.search.nodes[] | select(.isDraft | not) | .number]' \
    response.json > page-numbers.json
  jq -s 'add' qualifying-numbers.json page-numbers.json > numbers-next.json \
    && mv numbers-next.json qualifying-numbers.json

  jq -c --arg repo "${GITHUB_REPOSITORY}" --arg prefix "$MILESTONE_PREFIX" \
    "[.data.search.nodes[] | select(.isDraft | not) | select($qualifies) | .number]" \
    response.json > page-milestone-numbers.json
  jq -s 'add' milestone-numbers.json page-milestone-numbers.json > milestone-next.json \
    && mv milestone-next.json milestone-numbers.json

  # A PR closing more than 100 issues isn't realistic, but flag it loudly rather than silently miss it.
  still_truncated=$(jq --arg repo "${GITHUB_REPOSITORY}" --arg prefix "$MILESTONE_PREFIX" \
    "[.data.search.nodes[] | select(.isDraft | not) | select(.closingIssuesReferences.pageInfo.hasNextPage and ($qualifies | not)) | .number]" \
    response.json)
  [[ "$still_truncated" != "[]" ]] && echo "::warning::PR(s) $still_truncated close more than 100 issues and may be wrongly excluded from milestone-pr."

  has_next=$(jq -r '.data.search.pageInfo.hasNextPage' response.json)
  [[ "$has_next" != "true" ]] && break
  after=$(jq -r '.data.search.pageInfo.endCursor' response.json)
  [[ -n "$after" && "$after" != "null" ]] || { echo "::error::Missing discovery cursor"; exit 1; }

  if [[ "$page" -ge 20 ]]; then
    echo "::error::Discovery still truncated after 20 pages (2000 PRs)."
    exit 1
  fi
done
echo "Found $(jq 'length' qualifying-numbers.json) open PR(s) to evaluate."
echo "Found $(jq 'length' milestone-numbers.json) milestone PR(s) to stamp."

# Stamp milestone-pr on qualifying PRs. Removing it from PRs that stop qualifying is a follow-up.
for number in $(jq -r '.[]' milestone-numbers.json); do
  ensure_rate_limit_budget
  current_labels=$(gh pr view "$number" --repo "${GITHUB_REPOSITORY}" --json labels --jq '[.labels[].name]')
  has_milestone_label=$(jq 'any(. == "milestone-pr")' <<< "$current_labels")
  if [[ "$has_milestone_label" == "false" ]]; then
    ensure_rate_limit_budget
    gh pr edit "$number" --repo "${GITHUB_REPOSITORY}" --add-label "milestone-pr"
  fi
done
fi


set -euo pipefail

detail_query='
  query($owner: String!, $name: String!, $number: Int!) {
    repository(owner: $owner, name: $name) {
      pullRequest(number: $number) {
        number
        state
        isDraft
        author { login }
        baseRefName
        baseRef { refUpdateRule { requiredStatusCheckContexts } }
        labels(first: 100) { pageInfo { hasNextPage endCursor } nodes { name } }
        commits(last: 1) {
          nodes { commit {
            oid
            committedDate
            statusCheckRollup { contexts(first: 100) { pageInfo { hasNextPage endCursor } nodes {
              ... on CheckRun { name conclusion status startedAt checkSuite { app { databaseId } } }
              ... on StatusContext { context state createdAt }
            } } }
          } }
        }
        reviewThreads(first: 100) {
          pageInfo { hasNextPage endCursor }
          nodes { isResolved comments(last: 1) { nodes { author { login } createdAt } } }
        }
        # Only the newest 100 of each (the API page maximum), without pagination: a check about "the latest comment"
        # never needs older ones, but a PR with over 100 newer events could hide an unanswered maintainer comment.
        # For `unanswered` and the plain-comment nudge that only means a missed check or nudge, which is the quiet side.
        # A wrong nudge would need a maintainer review in view while the later reply of the author, in the comments
        # connection, was pushed out by more than 100 newer comments. Paginating would add API cost to every PR in the
        # sweep for that rare case.
        comments(last: 100) { nodes { id url bodyText author { login __typename } authorAssociation createdAt } }
        reviews(last: 100) { nodes { id url author { login __typename } authorAssociation state submittedAt bodyText commit { oid } inlineComments: comments(first: 1) { totalCount } } }
      }
    }
  }'
# Continuation queries for the three connections above, used to finish any that didn't fit in 100.
labels_page_query='
  query($owner: String!, $name: String!, $number: Int!, $after: String!) {
    repository(owner: $owner, name: $name) { pullRequest(number: $number) {
      labels(first: 100, after: $after) { pageInfo { hasNextPage endCursor } nodes { name } }
    } }
  }'
checks_page_query='
  query($owner: String!, $name: String!, $number: Int!, $after: String!) {
    repository(owner: $owner, name: $name) { pullRequest(number: $number) {
      commits(last: 1) { nodes { commit {
        statusCheckRollup { contexts(first: 100, after: $after) { pageInfo { hasNextPage endCursor } nodes {
          ... on CheckRun { name conclusion status startedAt checkSuite { app { databaseId } } }
          ... on StatusContext { context state createdAt }
        } } }
      } } }
    } }
  }'
threads_page_query='
  query($owner: String!, $name: String!, $number: Int!, $after: String!) {
    repository(owner: $owner, name: $name) { pullRequest(number: $number) {
      reviewThreads(first: 100, after: $after) {
        pageInfo { hasNextPage endCursor }
        nodes { isResolved comments(last: 1) { nodes { author { login } createdAt } } }
      }
    } }
  }'
owner="${GITHUB_REPOSITORY%/*}"
name="${GITHUB_REPOSITORY#*/}"

# Paginates one connection on $pr_file to completion, given its jq path and *_page_query. 20-page cap
# as a last-resort safety valve; the truncated-connection handling below still covers that case.
paginate_connection() {
  local pr_file="$1" conn_path="$2" query="$3" extra_page=0
  validate_connection "$pr_file" "$conn_path" || return 1
  while [[ "$(jq -r "${conn_path}.pageInfo.hasNextPage" "$pr_file")" == "true" ]]; do
    extra_page=$((extra_page + 1))
    if [[ "$extra_page" -gt 20 ]]; then
      echo "::warning::$conn_path on PR in $pr_file still has more pages after 20 extra fetches — leaving it truncated."
      break
    fi
    after=$(jq -r "${conn_path}.pageInfo.endCursor" "$pr_file")
    [[ -n "$after" && "$after" != "null" ]] || return 1
    gh api graphql -f query="$query" -f owner="$owner" -f name="$name" -F number="$number" -f after="$after" > page.json
    validate_connection page.json ".data.repository.pullRequest${conn_path}" || return 1
    jq --argjson extra "$(jq -c ".data.repository.pullRequest${conn_path}.nodes" page.json)" \
      "${conn_path}.nodes += \$extra" "$pr_file" > pr-next.json && mv pr-next.json "$pr_file"
    jq --argjson pi "$(jq -c ".data.repository.pullRequest${conn_path}.pageInfo" page.json)" \
      "${conn_path}.pageInfo = \$pi" "$pr_file" > pr-next.json && mv pr-next.json "$pr_file"
  done
}

# A check can run several times on one commit (a re-run, or a workflow triggered by more than one event), and the rollup
# lists every run. Only the newest run of each check says whether it passes now, so an earlier red run must not keep
# blocking a PR whose later run is green. A run that has not finished counts as the newest, so a queued re-run is
# never hidden behind an older result. Entries with no name are kept as they are: the pending check treats them as unknown.
# Pending wins over a newer completed run on purpose, as it does everywhere else in readiness: a PR is not ready while
# any run of a check is still going. That holds the PR only until the older run finishes (a hung one ends at its job
# timeout), after which the newest run decides. Ordering by start time instead would mark a PR ready under a run that
# is still in progress. Checks from different apps are different checks even with one name, so each app keeps its own.
latest_check_per_name() {
  jq -c '
    def name: .name // .context;
    def key: [name, (.checkSuite.app.databaseId? // null)];
    def stamp:
      if ((.status // "COMPLETED") != "COMPLETED") or .state == "PENDING" or .state == "EXPECTED" then "~"
      else (.startedAt // .createdAt // "") end;
    if .commits.nodes[0].commit.statusCheckRollup == null then .
    else .commits.nodes[0].commit.statusCheckRollup.contexts.nodes |= (
      [.[] | select(name == null)]
      + ([.[] | select(name != null)] | group_by(key) | map(max_by(stamp)))
    ) end' one-pr.json > one-pr-next.json && mv one-pr-next.json one-pr.json
}

fetch_pr_details() {
  gh api graphql -f query="$detail_query" -f owner="$owner" -f name="$name" -F number="$number" \
    | jq -c '.data.repository.pullRequest' > one-pr.json || return 1

  # A qualifying PR can close between discovery and here — skip rather than process a null result.
  if [[ "$(jq -r 'type' one-pr.json)" != "object" ]]; then
    echo "PR #$number: detail fetch returned nothing (closed mid-run?) — skipping."
    return 0
  fi
  [[ "$(jq -r '.state' one-pr.json)" == "OPEN" ]] || return 0
  [[ "$(jq -r '.author.login' one-pr.json)" == "dependabot[bot]" ]] && return 0
  if [[ "$(jq -r '.isDraft' one-pr.json)" == "true" ]]; then
    # A converted draft must not retain readiness; do not evaluate or comment on it.
    ensure_rate_limit_budget
    for label in ready-for-review needs-author-action workflow-approval-required; do
      gh pr edit "$number" --repo "$GITHUB_REPOSITORY" --remove-label "$label" || return 1
    done
    return 0
  fi

  paginate_connection one-pr.json ".labels" "$labels_page_query" || return 1
  # A missing rollup is pending CI, not a proven empty/successful connection.
  if [[ "$(jq -r '.commits.nodes[0].commit.statusCheckRollup' one-pr.json)" != "null" ]]; then
    paginate_connection one-pr.json ".commits.nodes[0].commit.statusCheckRollup.contexts" "$checks_page_query" || return 1
  fi
  paginate_connection one-pr.json ".reviewThreads" "$threads_page_query" || return 1
  latest_check_per_name || return 1

  cat one-pr.json >> pr-details.jsonl
}

# Written straight to a file, never through a bash variable — PR content can contain arbitrary text.
# Called in an `if` context (errexit suppressed), so every fallible command returns explicitly; a failed
# PR is skipped (never evaluated or mutated) and the run still fails after the remaining PRs are handled.
# A maintainer's plain comment the author has not answered: a PR comment, or the summary of a review that only comments.
# Inline comments are never nudged, and neither is the summary of a review that has inline comments: those are review
# threads, which the `threads` check already tracks. Only "Request changes" blocks readiness, so a plain comment may be
# a requested change the reviewer never marked as one. Prints the
# newest such comment as {id, url, who, text}, or null; always null unless the repository opts in with
# nudge_plain_comments. It only decides whether to ask the reviewer once, so it errs towards staying quiet:
#  - answered: the author commented, reviewed or replied in a review thread afterwards, or pushed. A review is for one
#    commit, so a different head means a push; a PR comment has no commit, so the head commit's date stands in.
#  - not a request: a `/command` (Prow), a bare LGTM or thanks, or an approval by the same reviewer afterwards.
#  - too old: only comments from the last 7 days, so enabling this never digs up old threads.
plain_comment_to_nudge() {
  if [[ "${NUDGE_PLAIN_COMMENTS:-false}" != "true" ]]; then echo null; return 0; fi
  jq -c --argjson days "$NUDGE_WINDOW_DAYS" '
    def human: (.author.__typename // "") != "Bot" and ((.author.login // "") | endswith("[bot]") | not);
    def maintainer: .authorAssociation == "OWNER" or .authorAssociation == "MEMBER" or .authorAssociation == "COLLABORATOR";
    def routine: (.bodyText // "") | test("^\\s*/") or test("^\\s*(lgtm|looks good( to me)?|thanks|thank you|ty|\\+1|👍)[\\s.!]*$"; "i");
    # Quoted back to the reviewer, so it must not ping anyone (@), cross-link an issue or PR (#), or carry HTML or a
    # marker comment (< >). One line, at most 100 characters.
    def excerpt:
      ((.bodyText // "") | gsub("[@#<>]"; "") | gsub("\\s+"; " ") | gsub("^ | $"; "")) as $t
      | if ($t | length) > 100 then $t[0:100] + "…" else $t end;
    .author.login as $author
    | (.commits.nodes[0].commit.oid // "") as $head
    | (.commits.nodes[0].commit.committedDate // "") as $pushed
    | (now - $days * 86400) as $since
    | ([.reviews.nodes[]? | select(human and .state == "APPROVED") | {who: (.author.login // ""), at: .submittedAt}]) as $approvals
    | ([.comments.nodes[]? | select(human) | {who: (.author.login // ""), at: .createdAt}]
       + [.reviews.nodes[]? | select(human) | select(.state != "PENDING") | {who: (.author.login // ""), at: .submittedAt}]
       + [.reviewThreads.nodes[]?.comments.nodes[]? | {who: (.author.login // ""), at: .createdAt}]) as $events
    | ([$events[] | select(.who == $author) | .at] | max // "") as $answered
    | [(.comments.nodes[]? | select(human and maintainer and .author.login != $author)
          | {id, url, text: excerpt, who: .author.login, at: .createdAt, routine: routine, pushed: ($pushed > .createdAt)}),
       (.reviews.nodes[]? | select(human and maintainer and .author.login != $author)
          | select(.state == "COMMENTED" and ((.bodyText // "") != ""))
          | select((.inlineComments.totalCount // 1) == 0)
          | {id, url, text: excerpt, who: .author.login, at: .submittedAt, routine: routine, pushed: ((.commit.oid // "") != $head)})]
    | map(. as $c | select(
        ($c.at > $answered) and ($c.pushed | not) and ($c.routine | not)
        and (($c.at | fromdateiso8601) > $since)
        and ([$approvals[] | select(.who == $c.who and .at > $c.at)] | length == 0)
        and ($c.id | test("^[A-Za-z0-9_=-]+$")) and ($c.who | test("^[A-Za-z0-9-]+$"))))
    | sort_by(.at) | last // null | if . == null then null else {id, url, who, text} end' pr.json
}

# Prints the status checks the PR's base branch requires, as a JSON array of {context, integration_id}: those of its
# rulesets (fetched once per branch) and of classic branch protection (from the detail query, which names no app).
# Fails if the rulesets can't be read. The endpoint needs only metadata read access, which every token has.
required_checks() {
  local base=$1 cache
  cache="required-checks-$(printf '%s' "$base" | sha1sum | cut -c1-12).json"
  if [[ ! -f "$cache" ]]; then
    gh api "repos/${GITHUB_REPOSITORY}/rules/branches/$(jq -rn --arg b "$base" '$b | @uri')" --paginate \
      --jq '[.[] | select(.type == "required_status_checks") | .parameters.required_status_checks[]
        | {context, integration_id: (.integration_id // null)}]' \
      > "$cache.pages" || return 1
    jq -cs 'add // []' "$cache.pages" > "$cache" || return 1
  fi
  jq -c --slurpfile rules "$cache" \
    '$rules[0] + [(.baseRef.refUpdateRule.requiredStatusCheckContexts // [])[] | {context: ., integration_id: null}]
      | unique' pr.json
}

fetch_comment_bodies() {
  # The live PR was already checked. Defer instead of sleeping and writing based on that stale snapshot.
  local allow_secondary_retry=false
  # Extract bodies after splitting HTTP headers; a Markdown code block can contain an HTTP status line.
  gh api "repos/${GITHUB_REPOSITORY}/issues/$1/comments" --paginate | jq -r '.[].body'
}

fetch_failures=0
NUDGE_WINDOW_DAYS=7
# Each PR is fetched just before it is evaluated, not all up front, so a sweep never acts on a snapshot taken
# minutes earlier while a single-PR run, in its own concurrency group, has since acted on newer state.
for number in $(jq -r '.[]' qualifying-numbers.json); do
  ensure_rate_limit_budget
  : > pr-details.jsonl
  if ! fetch_pr_details; then
    [[ -f .rate-limit-exhausted ]] && rate_limit_skip
    echo "::warning::PR #$number: detail fetch failed — skipping this PR."
    fetch_failures=$((fetch_failures + 1))
    continue
  fi
  # Closed, Dependabot's, or a draft: fetch_pr_details has already handled it.
  [[ -s pr-details.jsonl ]] || continue
  jq -c '.' pr-details.jsonl > pr.json

  number=$(jq -r '.number' pr.json)
  author=$(jq -r '.author.login' pr.json)
  findings=$(jq -c -f readiness-checks.jq pr.json)
  # infra_checks aren't the author's to fix — FYI comment below, not a reason to withhold ready-for-review.
  blocking=$(jq -c '[.[] | select(.id != "infra_checks")]' <<< "$findings")
  infra_finding=$(jq -c '[.[] | select(.id == "infra_checks")]' <<< "$findings")
  has_label=$(jq -r '[.labels.nodes[].name] | any(. == "needs-author-action")' pr.json)
  has_ready_label=$(jq -r '[.labels.nodes[].name] | any(. == "ready-for-review")' pr.json)
  has_approval_label=$(jq -r '[.labels.nodes[].name] | any(. == "workflow-approval-required")' pr.json)

  # A maintainer's exempt label (e.g. hold) means hands off: leave every label and comment as it is.
  if jq -e --argjson exemptions "$EXEMPT_LABELS" \
    'any(.labels.nodes[]; .name as $l | $exemptions | index($l) != null)' pr.json > /dev/null; then
    echo "PR #$number: exempt label present — leaving labels as-is."
    continue
  fi

  # Gated workflows are absent from the rollup, so the PR would look clean. Matched by head SHA
  # (`pull_requests` is empty on fork runs); on lookup failure, skip the PR.
  head_sha=$(jq -r '.commits.nodes[0].commit.oid' pr.json)
  if [[ ! "$head_sha" =~ ^[0-9a-f]{40,64}$ ]]; then
    echo "::warning::PR #$number: missing head SHA — leaving labels as-is."
    continue
  fi
  # Set when part of the data could not be read: readiness is then unproven, so the PR loses ready-for-review (once the
  # race guards below pass) and keeps every other label as it is.
  unproven=""
  gated=false
  if ! gated_count=$(gh api "repos/${GITHUB_REPOSITORY}/actions/runs?head_sha=${head_sha}&status=action_required&per_page=1" --jq '.total_count') \
    || [[ ! "$gated_count" =~ ^[0-9]+$ ]]; then
    unproven="could not check for workflow runs awaiting approval"
  elif [[ "$gated_count" -gt 0 ]]; then
    gated=true
  fi

  # A truncated connection means "no findings" is unproven — never clear labels based on it.
  truncated=$(jq -r '
    [.labels.pageInfo.hasNextPage,
     (.commits.nodes[0].commit.statusCheckRollup.contexts.pageInfo.hasNextPage // false),
     .reviewThreads.pageInfo.hasNextPage]
    | any' pr.json)
  [[ -z "$unproven" && "$truncated" == "true" ]] && unproven="truncated connection"

  # A check still running isn't a finding — don't mark ready until it settles. No check data at all
  # (rollup absent, or empty — e.g. right after a PR opens) counts as pending too, not "clean."
  pending=$(jq -r '
    (.commits.nodes[0].commit.statusCheckRollup.contexts.nodes | length == 0) or
    ([.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[]?
      | select((.name == null and .context == null) or
          (.status == null and .state == null) or
          (.status == "COMPLETED" and .conclusion == null) or
          (.status? and .status != "COMPLETED") or .state? == "PENDING" or .state? == "EXPECTED")]
     | length > 0)' pr.json)

  # A required check that never reported is absent from the rollup, so a PR whose only check is DCO would look clean.
  # That happens when an approval request expires (the runs end as failures with no jobs) or no run ever started.
  # Once nothing else is pending it won't arrive by itself: a maintainer has to approve or re-run CI.
  base_ref=$(jq -r '.baseRefName // ""' pr.json)
  if [[ -z "$base_ref" ]] || ! required=$(required_checks "$base_ref"); then
    [[ -z "$unproven" ]] && unproven="could not read the required checks of its base branch"
    required='[]'
  fi
  # A check pinned to an app only counts when that app reported it. A status context names no app, so its name decides.
  missing=$(jq -r --argjson required "$required" '
    [.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[]?
      | {name: (.name // .context), app: (if .name then .checkSuite.app.databaseId else null end), status: (.name == null)}]
    as $reported
    | [$required[] | . as $r
        | select(any($reported[]; .name == $r.context
            and ($r.integration_id == null or .status or .app == $r.integration_id)) | not)
        | .context]
    | unique | join(", ")' pr.json)
  if [[ -n "$missing" && "$pending" == "false" ]]; then
    gated=true
    gated_reason="required check(s) never reported: $missing"
  elif [[ "$gated" == "true" ]]; then
    gated_reason="$gated_count workflow run(s) awaiting approval"
  fi

  # Refresh the budget before the live-state check: quota lookup can back off while the head changes.
  ensure_rate_limit_budget

  # Do not clear labels or report readiness for data from a head that changed during pagination.
  gh api "repos/${GITHUB_REPOSITORY}/pulls/$number" > live-pr.json
  if ! jq -e --arg head "$head_sha" \
    '.state == "open" and .draft == false and .head.sha == $head' live-pr.json > /dev/null; then
    echo "::warning::PR #$number: state/draft/head changed during evaluation — leaving labels as-is."
    continue
  fi
  # A person or another workflow can still relabel the PR during a sweep. Don't overwrite newer labels with
  # a classification based on the old snapshot.
  if [[ "$mode" == "sweep" ]] && ! jq -e --slurpfile snapshot pr.json '
    def managed: map(select(. == "ready-for-review" or . == "needs-author-action" or
      . == "workflow-approval-required")) | sort;
    ([.labels[].name] | managed) == ([$snapshot[0].labels.nodes[].name] | managed)' live-pr.json > /dev/null; then
    echo "PR #$number: readiness labels changed during the sweep — leaving them to the run that changed them."
    continue
  fi

  if [[ -n "$unproven" ]]; then
    # Never clear author-action/approval labels based on partial data, and never let it keep claiming ready.
    [[ "$has_ready_label" == "true" ]] && gh pr edit "$number" --repo "$GITHUB_REPOSITORY" --remove-label ready-for-review
    echo "::warning::PR #$number: $unproven — removed ready-for-review if present, not evaluating readiness."
    continue
  fi

  if [[ "$gated" == "true" && "$has_approval_label" == "false" ]]; then
    gh pr edit "$number" --repo "${GITHUB_REPOSITORY}" --add-label "workflow-approval-required"
  elif [[ "$gated" == "false" && "$has_approval_label" == "true" ]]; then
    gh pr edit "$number" --repo "${GITHUB_REPOSITORY}" --remove-label "workflow-approval-required"
  fi

  if [[ "$blocking" == "[]" ]]; then
    if [[ "$gated" == "true" ]]; then
      # Not the author's to fix, but never ready while CI hasn't run.
      [[ "$has_ready_label" == "true" ]] && gh pr edit "$number" --repo "${GITHUB_REPOSITORY}" --remove-label "ready-for-review"
      [[ "$has_label" == "true" ]] && gh pr edit "$number" --repo "${GITHUB_REPOSITORY}" --remove-label "needs-author-action"
      echo "PR #$number: $gated_reason — not ready-for-review."
    elif [[ "$pending" == "true" ]]; then
      # A new commit's checks aren't settled yet — don't let an old ready-for-review keep claiming so.
      [[ "$has_ready_label" == "true" ]] && gh pr edit "$number" --repo "${GITHUB_REPOSITORY}" --remove-label "ready-for-review"
      echo "PR #$number: checks still pending — removed ready-for-review if present."
    else
      nudge_target=$(plain_comment_to_nudge)
      if [[ "$infra_finding" != "[]" ]]; then
        infra_message=$(jq -r '.[0].message' <<< "$infra_finding")
        infra_marker="<!-- pr-readiness-check-infra: $(printf '%s' "$infra_message" | sha1sum | cut -c1-12) -->"
      fi
      if [[ "$infra_finding" != "[]" || "$nudge_target" != "null" ]]; then
        fetch_comment_bodies "$number" > comments.txt
      fi
      [[ "$has_label" == "true" ]] && gh pr edit "$number" --repo "${GITHUB_REPOSITORY}" --remove-label "needs-author-action"
      [[ "$has_ready_label" == "false" ]] && gh pr edit "$number" --repo "${GITHUB_REPOSITORY}" --add-label "ready-for-review"

      if [[ "$infra_finding" != "[]" ]]; then
        # Marker hashes the message, so a different red check later gets its own comment.
        if ! grep -qF -- "$infra_marker" comments.txt; then
          post_marker_comment "$number" "$infra_marker" "$infra_marker
Everything else here looks ready, so this is labelled \`ready-for-review\`. ${infra_message}"
        fi
      fi

      if [[ "$nudge_target" != "null" ]]; then
        # One per head commit, not per comment: reviewers talking to each other must not trigger a nudge per message.
        # A push answers the comment, so the same comment is never nudged under two heads.
        nudge_marker="<!-- pr-readiness-check-nudge: $head_sha -->"
        if ! grep -qF -- "$nudge_marker" comments.txt; then
          nudge_quote=$(jq -r '.text' <<< "$nudge_target")
          # Added after the substitution: $(...) would strip the blank line that ends the quote.
          [[ -n "$nudge_quote" ]] && nudge_quote="> ${nudge_quote}"$'\n\n'
          post_marker_comment "$number" "$nudge_marker" "$nudge_marker
@$(jq -r '.who' <<< "$nudge_target"), in [your comment]($(jq -r '.url' <<< "$nudge_target")):

${nudge_quote}This PR is ready for review and that comment has had no reply or push since. Is it a requested change? If so, please submit it as **Request changes**. The bot then tracks it until the author replies or pushes. If you'd rather not use a formal review, add \`hold\` to stop the bot changing labels on this PR, and remove it once the comment is resolved."
        fi
      fi
    fi
    continue
  fi

  ids=$(jq -r '[.[].id] | sort | join(",")' <<< "$blocking")
  marker="<!-- pr-readiness-check: $ids -->"
  # REST, fully paginated — a GraphQL comments(last: 100) cap could miss the marker on a busy PR.
  # Fetched to a file first, then searched — piping straight into `grep -q` would let grep close the
  # pipe on an early match, SIGPIPE-ing gh mid-fetch and (with pipefail) reporting failure even though
  # the marker was genuinely found.
  fetch_comment_bodies "$number" > comments.txt
  already_reported=false
  grep -qF -- "$marker" comments.txt && already_reported=true

  [[ "$has_label" == "false" ]] && gh pr edit "$number" --repo "${GITHUB_REPOSITORY}" --add-label "needs-author-action"
  [[ "$has_ready_label" == "true" ]] && gh pr edit "$number" --repo "${GITHUB_REPOSITORY}" --remove-label "ready-for-review"
  [[ "$already_reported" == "true" ]] && continue

  items=$(jq -r '.[] | "- " + .message' <<< "$blocking")
  body=$(printf '%s\n\n@%s this PR needs a bit more before it can be reviewed:\n%s' "$marker" "$author" "$items")

  post_marker_comment "$number" "$marker" "$body"
done

if [[ "$fetch_failures" -gt 0 ]]; then
  echo "::error::$fetch_failures PR detail fetch(es) failed; those PRs were skipped."
  exit 1
fi
