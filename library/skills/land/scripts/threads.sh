#!/usr/bin/env bash
# threads.sh: list the PR's unresolved review threads. Prints one line:
#   resolved     exit 0: no review thread is unresolved
#   unresolved   exit 3: followed by one "<path>:<line> <url>" line per thread
# Any other failure exits 1.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

[ $# -eq 0 ] || die "usage: threads.sh"
need_gh
load_config
load_pr

# The repository comes from GH_REPO (need_gh), never from the checkout.
# The $ names in the query are GraphQL variables, not shell ones.
# shellcheck disable=SC2016
open=$(cd "$WORKTREE" && gh api graphql --paginate -F owner="$GH_OWNER" -F repo="$GH_NAME" -F number="$PR" -f query='
  query($owner: String!, $repo: String!, $number: Int!, $endCursor: String) {
    repository(owner: $owner, name: $repo) {
      pullRequest(number: $number) {
        reviewThreads(first: 100, after: $endCursor) {
          pageInfo { hasNextPage endCursor }
          nodes {
            isResolved
            path
            line
            comments(first: 1) { nodes { url } }
          }
        }
      }
    }
  }' --jq '.data.repository.pullRequest.reviewThreads.nodes[]
  | select(.isResolved | not)
  | "\(.path):\(.line // "?") \(.comments.nodes[0].url // "")"') ||
	die "gh api graphql failed reading the review threads of PR #$PR"

if [ -z "$open" ]; then
	echo resolved
	exit 0
fi
echo unresolved
printf '%s\n' "$open"
exit 3
