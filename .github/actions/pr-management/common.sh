#!/usr/bin/env bash
export TZ=UTC
# Central mutation guard, also used by the offline integration tests.
gh() {
  if [[ "$DRY_RUN" == "true" && "$1" == "pr" && "$2" =~ ^(edit|comment|close)$ ]]; then
    printf '[dry-run]'
    printf ' %q' "$@"
    printf '\n'
    return 0
  fi
  if [[ "$1" == "api" && "$2" == "graphql" ]]; then
    local response="gh-response-${BASHPID:-$$}-${RANDOM}.json"
    if ! command gh "$@" > "$response"; then rm -f -- "$response"; return 1; fi
    if ! jq -e '(.errors == null or (.errors | length == 0)) and
      (.data | type == "object")' "$response" > /dev/null; then
      echo "::error::Incomplete GraphQL response" >&2
      rm -f -- "$response"
      return 1
    fi
    cat "$response"
    rm -- "$response"
    return 0
  fi
  command gh "$@"
}

# Posts a comment whose body starts with $marker, then removes duplicates of it. A single-PR run and the sweep can
# both pass a check-then-post marker test at the same time, and GitHub has no conditional create, so each poster
# keeps the oldest comment carrying the marker and deletes the rest. Every poster picks the same survivor, and
# deleting a comment the other run already removed is harmless. Only comments by the account that just posted are
# considered, so a user comment that quotes or starts with the marker is never deleted or kept in place of the
# bot's. Cleanup is best effort and never fails the run.
post_marker_comment() {
  local number="$1" marker="$2" body="$3" url new_id ids id
  url=$(gh pr comment "$number" --repo "$GITHUB_REPOSITORY" --body "$body") || return 1
  printf '%s\n' "$url"
  [[ "$DRY_RUN" == "true" ]] && return 0
  new_id="${url##*#issuecomment-}"
  if [[ ! "$new_id" =~ ^[0-9]+$ ]]; then
    echo "::warning::Could not read the new comment ID on #$number; skipping duplicate cleanup"
    return 0
  fi
  if ! ids=$(gh api "repos/${GITHUB_REPOSITORY}/issues/$number/comments" --paginate \
    --jq '.[] | {id, body, login: .user.login}' |
    jq -rs --arg m "$marker" --argjson new "$new_id" '
      (map(select(.id == $new)) | first | .login) as $poster
      | if $poster == null then error("new comment not listed") else . end
      | [.[] | select(.login == $poster and (.body | startswith($m))) | .id] | sort | .[1:][]'); then
    echo "::warning::Could not list comments on #$number to remove duplicate markers"
    return 0
  fi
  for id in $ids; do
    gh api --method DELETE "repos/${GITHUB_REPOSITORY}/issues/comments/$id" > /dev/null ||
      echo "::warning::Could not delete duplicate comment $id on #$number"
  done
  return 0
}

validate_connection() {
  jq -e "$2 | type == \"object\" and (.nodes | type == \"array\") and
    (.pageInfo | type == \"object\") and (.pageInfo.hasNextPage | type == \"boolean\")" "$1" > /dev/null
}
