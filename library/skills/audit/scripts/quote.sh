#!/bin/sh
# quote.sh <glob> <path>...: prints each path the glob matches, quoted for sh and each after a space, for an
# [enforce] command's {files}. A glob with no slash matches the file name, one with a slash the whole path, and an
# empty glob every path, as the ratchet's globs do. Paths come as arguments (from xargs -0), so any name is whole.
set -u
glob=$1
shift
for path do
	if [ -n "$glob" ]; then
		case "$glob" in
		*/*) target=$path ;;
		*) target=${path##*/} ;;
		esac
		# shellcheck disable=SC2254 # the glob is a pattern on purpose.
		case "$target" in
		$glob) ;;
		*) continue ;;
		esac
	fi
	quoted="" rest=$path
	while :; do
		case $rest in
		*\'*)
			quoted="$quoted${rest%%\'*}'\\''"
			rest=${rest#*\'}
			;;
		*)
			quoted="$quoted$rest"
			break
			;;
		esac
	done
	printf " '%s'" "$quoted"
done
