# shellcheck shell=bash disable=SC2034 # load_config sets globals for the sourcing scripts.
# Shared helpers for the land scripts. Source it; do not run it.
# Written for the macOS system bash (3.2): no associative arrays or mapfile.

set -euo pipefail

POLARIS_BIN=${POLARIS_BIN:-polaris}
SCRIPTS=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

die() {
	echo "land: $*" >&2
	exit 1
}

log() {
	echo "land: $*" >&2
}

need() {
	local tool
	for tool in "$@"; do
		command -v "$tool" >/dev/null 2>&1 || die "$tool not found on PATH"
	done
}

# need_gh checks gh is on PATH and GH_REPO names the delivery repository,
# and sets GH_OWNER and GH_NAME from it. Every gh call in these scripts
# relies on GH_REPO, which Polaris sets for the session when GitHub delivery
# is on: gh pr commands read it, and gh api fills {owner}/{repo} from it.
# Without it gh guesses from the checkout's remotes and can pick an upstream
# project instead of the repository the PR lives in.
need_gh() {
	need gh
	case "${GH_REPO:-}" in
	'') die "GH_REPO is not set: Polaris sets it when GitHub delivery is on" ;;
	*/*/* | /* | */ | *[!A-Za-z0-9._/-]*) die "GH_REPO \"$GH_REPO\" is not an owner/repo name" ;;
	*/*) ;;
	*) die "GH_REPO \"$GH_REPO\" is not an owner/repo name" ;;
	esac
	GH_OWNER=${GH_REPO%%/*}
	GH_NAME=${GH_REPO#*/}
	export GH_REPO
}

# load_config reads `polaris proof config --json` and sets ORDER, SESSION,
# STATE_DIR, BASELINE_DIR, REMOTE ([github].remote, where order branches are
# pushed), WORKTREE and WORK (this order's land files). The base branch comes
# from the PR itself (load_pr), not from [github].base.
load_config() {
	local json dir
	need jq git "$POLARIS_BIN"
	ORDER=${POLARIS_ORDER_ID:-}
	[ -n "$ORDER" ] || die "POLARIS_ORDER_ID is not set: run inside a Polaris session"
	case "$ORDER" in
	*[!A-Za-z0-9._-]* | .* | -*) die "POLARIS_ORDER_ID $ORDER is not a safe directory name" ;;
	esac
	SESSION=${POLARIS_SESSION_ID:-}
	[ -n "$SESSION" ] || die "POLARIS_SESSION_ID is not set: run inside a Polaris session"
	case "$SESSION" in
	*[!A-Za-z0-9._-]* | .* | -*) die "POLARIS_SESSION_ID $SESSION is not a safe file name" ;;
	esac
	json=$("$POLARIS_BIN" proof config --json) || die "polaris proof config --json failed"
	STATE_DIR=$(jq -r '.state_dir' <<<"$json")
	BASELINE_DIR=$(jq -r '.baseline_dir' <<<"$json")
	REMOTE=$(jq -r '.remote // ""' <<<"$json")
	case "$REMOTE" in
	'' | *[!A-Za-z0-9._/-]* | -*) die "polaris proof config: \"$REMOTE\" is not a safe remote name" ;;
	esac
	for dir in "$STATE_DIR" "$BASELINE_DIR"; do
		case "$dir" in
		/*) ;;
		*) die "polaris proof config: \"$dir\" is not an absolute path" ;;
		esac
	done
	WORKTREE=${POLARIS_WORKTREE:-$(git rev-parse --show-toplevel 2>/dev/null || pwd)}
	WORK="$STATE_DIR/land/$ORDER"
	mkdir -p "$WORK"
}

# load_pr sets PR, BASE and BRANCH from the pr.json start.sh wrote.
load_pr() {
	[ -s "$WORK/pr.json" ] || die "no PR recorded in $WORK: run start.sh first"
	PR=$(jq -r '.number' "$WORK/pr.json")
	BASE=$(jq -r '.baseRefName' "$WORK/pr.json")
	BRANCH=$(jq -r '.headRefName' "$WORK/pr.json")
	case "$PR" in
	'' | *[!0-9]*) die "pr.json: PR number \"$PR\" is not a number" ;;
	esac
}

# git_wt runs git in the worktree.
git_wt() {
	git -C "$WORKTREE" "$@"
}

# require_clean fails when the worktree has uncommitted changes or a rebase
# in progress.
require_clean() {
	local dir
	dir=$(git_wt rev-parse --git-dir)
	case "$dir" in
	/*) ;;
	*) dir="$WORKTREE/$dir" ;;
	esac
	if [ -d "$dir/rebase-merge" ] || [ -d "$dir/rebase-apply" ]; then
		die "a rebase is in progress in $WORKTREE"
	fi
	[ -z "$(git_wt status --porcelain)" ] || die "the worktree has uncommitted changes: commit or discard them first"
}
