#!/bin/sh
# markdown.sh <base>: lists each markdown file the change from <base> adds (see lib.sh), and exits 1 when there is any.
set -u
here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$here/lib.sh"
start_audit markdown "${1:?usage: markdown.sh <base>}"

findings=$({
	committed A '*.md' '*.markdown' '*.MD'
	uncommitted_new '*.md' '*.markdown' '*.MD'
} | LC_ALL=C sort -u | sed 's/$/: new markdown file/')

[ -z "$findings" ] && exit 0
printf '%s\n' "$findings"
exit 1
