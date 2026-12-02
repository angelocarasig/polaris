#!/usr/bin/env bash
# bench.sh --name <metric> --label <plain name> --unit <unit> --better lower|higher --threshold <pct>
#          [--statistic <what each number is>] [--runs <n>] [--base <sha>] [--setup <command>] -- <command>
# bench.sh --path
#
# Measures one metric the same way at the base commit, in a throwaway checkout, and at head, your worktree. It runs
# --setup once in each checkout (a release build, say), then <command> <n> times on each side, in ABBA pairs (base
# then head, head then base, ...), so warmup and drift favour neither. <command> runs with sh -c in the checkout and
# prints the measurement, a number in <unit>, as its last line; a run that exits non-zero or prints no number stops
# the measurement.
#
# Appends the metric (each side's runs, median, interquartile range and [min, max] range) to <work dir>/perf.json,
# the meta for `polaris proof add --kind perf`, replacing a metric of the same name, and writes the raw runs, their
# order, the machine's load as the runs began and each sample's 1-minute load to <work dir>/raw/<metric>.json,
# flagging each sample taken with the load over the core count (BENCH_HIGH_LOAD overrides) and warning on stderr. The work dir is <state_dir>/profile/<order>/<holder>.
# --runs defaults to 7 and must be at least 5; --base defaults to the order's recorded base commit.
# --path prints perf.json's path. The throwaway checkout is removed however the script ends.
# Written for the macOS system bash (3.2).

set -euo pipefail

POLARIS_BIN=${POLARIS_BIN:-polaris}

die() {
	echo "bench: $*" >&2
	exit 1
}

need() {
	local tool
	for tool in "$@"; do
		command -v "$tool" >/dev/null 2>&1 || die "$tool not found on PATH"
	done
}

need jq git "$POLARIS_BIN"
order=${POLARIS_ORDER_ID:-}
holder=${POLARIS_AGENT_ID:-${POLARIS_TASK_KEY:-}}
[ -n "$order" ] || die "POLARIS_ORDER_ID is not set: run inside a Polaris session"
[ -n "$holder" ] || die "neither POLARIS_AGENT_ID nor POLARIS_TASK_KEY is set: run inside an agent or stage session"
for name in "$order" "$holder"; do
	case "$name" in
	*[!A-Za-z0-9._-]* | .* | -*) die "\"$name\" is not a safe directory name" ;;
	esac
done
config=$("$POLARIS_BIN" proof config --json) || die "polaris proof config --json failed"
state_dir=$(jq -r '.state_dir' <<<"$config")
case "$state_dir" in
/*) ;;
*) die "state_dir \"$state_dir\" is not an absolute path" ;;
esac
work="$state_dir/profile/$order/$holder"
perf="$work/perf.json"

if [ "${1:-}" = --path ]; then
	echo "$perf"
	exit 0
fi

usage="usage: bench.sh --name <metric> --label <plain name> --unit <unit> --better lower|higher --threshold <pct> [--statistic <what each number is>] [--runs <n>] [--base <sha>] [--setup <command>] -- <command>"
name="" unit="" better="" threshold="" runs=7 base="" setup="" label="" statistic=""
while [ $# -gt 0 ]; do
	case "$1" in
	--) shift; break ;;
	--name | --unit | --better | --threshold | --runs | --base | --setup | --label | --statistic)
		[ $# -ge 2 ] || die "$usage"
		case "$1" in
		--name) name=$2 ;;
		--label) label=$2 ;;
		--statistic) statistic=$2 ;;
		--unit) unit=$2 ;;
		--better) better=$2 ;;
		--threshold) threshold=$2 ;;
		--runs) runs=$2 ;;
		--base) base=$2 ;;
		--setup) setup=$2 ;;
		esac
		shift 2
		;;
	*) die "$usage" ;;
	esac
done
command=$*
[ -n "$name" ] && [ -n "$unit" ] && [ -n "$command" ] || die "$usage"
[[ $name =~ [A-Za-z0-9] ]] || die "--name \"$name\" has no letters or digits to name the metric by"
[[ $label =~ [A-Za-z] ]] ||
	die "no --label: name the metric in plain words, as the PR body's performance table shows it, such as \"Reader first page\""
case "$better" in
lower | higher) ;;
*) die "--better is \"$better\": want lower or higher" ;;
esac
[[ $threshold =~ ^[0-9]+(\.[0-9]+)?$ ]] || die "--threshold \"$threshold\" is not a percentage"
[[ $runs =~ ^[0-9]+$ ]] && [ "$runs" -ge 5 ] ||
	die "--runs $runs: measure each side at least 5 times, alternating, so a difference is not noise"
if [ -z "$base" ]; then
	base=$(jq -r '.order_base // ""' <<<"$config")
	[ -n "$base" ] || die "no --base given, and the order has no recorded base commit"
fi
head_dir=${POLARIS_WORKTREE:-$(git rev-parse --show-toplevel)}
base=$(git -C "$head_dir" rev-parse --verify --quiet "$base^{commit}") || die "$base is not a commit"

tmp=""
cleanup() {
	[ -n "$tmp" ] || return 0
	git -C "$head_dir" worktree remove --force "$tmp/base" >/dev/null 2>&1 || true
	rm -rf "$tmp"
	git -C "$head_dir" worktree prune >/dev/null 2>&1 || true
	tmp=""
}
trap cleanup EXIT
trap 'cleanup; exit 130' INT
trap 'cleanup; exit 143' TERM

tmp=$(mktemp -d "${TMPDIR:-/tmp}/bench.XXXXXX")
git -C "$head_dir" worktree add --quiet --detach "$tmp/base" "$base" >/dev/null 2>&1 ||
	die "could not check out the base commit $base in a temporary worktree"

dir_of() {
	if [ "$1" = base ]; then echo "$tmp/base"; else echo "$head_dir"; fi
}

if [ -n "$setup" ]; then
	for side in base head; do
		(cd "$(dir_of "$side")" && sh -c "$setup") >"$tmp/setup-$side.log" 2>&1 ||
			die "--setup failed at $side: $(tail -n 5 "$tmp/setup-$side.log")"
	done
fi

# load1 prints the 1-minute load average, or -1 when uptime does not say.
load1() {
	local l
	l=$(uptime | sed -n 's/.*load averages*: *\([0-9.]*\).*/\1/p')
	echo "${l:--1}"
}
cores=$(sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || echo 1)
# A sample taken while the 1-minute load is over this ran on a contended
# machine: other builds, tests or simulators took the cores it timed.
high_load=${BENCH_HIGH_LOAD:-$cores}
[[ $high_load =~ ^[0-9]+(\.[0-9]+)?$ ]] || die "BENCH_HIGH_LOAD \"$high_load\" is not a number"

# The machine's load as the runs start, before they add their own.
load=$(uptime)
base_values="" head_values="" order_json="" samples_json="" flagged=0
for i in $(seq 1 "$runs"); do
	# ABBA: odd pairs run base first, even pairs head first, so neither
	# side always runs on a machine the other just warmed.
	sides="base head"
	[ $((i % 2)) -eq 0 ] && sides="head base"
	for side in $sides; do
		status=0
		sample_load=$(load1)
		out=$(cd "$(dir_of "$side")" && sh -c "$command" 2>&1) || status=$?
		[ "$status" -eq 0 ] || die "run $i at $side failed (exit $status): $(printf '%s\n' "$out" | tail -n 5)"
		value=$(printf '%s\n' "$out" | awk 'NF { last = $0 } END { gsub(/^[ \t]+|[ \t]+$/, "", last); print last }')
		[[ $value =~ ^-?[0-9]+(\.[0-9]+)?([eE][-+]?[0-9]+)?$ ]] ||
			die "run $i at $side printed \"$value\" last, not a number in $unit"
		if [ "$side" = base ]; then base_values="$base_values $value"; else head_values="$head_values $value"; fi
		order_json="$order_json\"$side\","
		high=false
		if awk -v l="$sample_load" -v h="$high_load" 'BEGIN { exit !(l > h) }'; then
			high=true
			flagged=$((flagged + 1))
		fi
		samples_json="$samples_json{\"run\":$i,\"side\":\"$side\",\"value\":$value,\"load\":$sample_load,\"high_load\":$high},"
	done
done
cleanup
if [ "$flagged" -gt 0 ]; then
	echo "bench: $flagged of $((runs * 2)) samples ran with the 1-minute load over $high_load ($cores cores): the machine was contended; find what else ran and measure again when it is quiet" >&2
fi

mkdir -p "$work/raw"
slug=$(printf '%s' "$name" | tr '[:upper:]' '[:lower:]' | tr -c 'a-z0-9' '-' | sed 's/--*/-/g; s/^-//; s/-$//')
# to_json turns a space-separated list of numbers into a JSON array.
to_json() { printf '[%s]' "$(printf '%s' "$1" | tr ' ' '\n' | awk 'NF' | paste -sd, -)"; }
jq -nc --argjson base "$(to_json "$base_values")" --argjson head "$(to_json "$head_values")" \
	--argjson order "[${order_json%,}]" --arg load "$load" --arg command "$command" --arg setup "$setup" \
	--argjson samples "[${samples_json%,}]" --argjson cores "$cores" --argjson high "$high_load" --argjson flagged "$flagged" \
	'{command: $command, setup: $setup, base: $base, head: $head, order: $order, load: $load,
	  cores: $cores, high_load_over: $high, high_load_samples: $flagged, samples: $samples}' >"$work/raw/$slug.json"

metric=$(jq -nc --arg name "$name" --arg label "$label" --arg unit "$unit" --arg better "$better" --argjson threshold "$threshold" \
	--argjson runs "$runs" --argjson base "$(to_json "$base_values")" --argjson head "$(to_json "$head_values")" '
	# q is the p-quantile by linear interpolation between the closest
	# ranks, as polaris proof add checks it.
	def q(p): sort | ((length - 1) * p) as $h | ($h | floor) as $l
		| if $l + 1 < length then .[$l] + ($h - $l) * (.[$l + 1] - .[$l]) else .[$l] end;
	{name: $name, label: $label, unit: $unit, better: $better, runs: $runs, threshold_pct: $threshold,
	 base_runs: $base, head_runs: $head,
	 base: ($base | q(0.5)), head: ($head | q(0.5)),
	 base_iqr: [($base | q(0.25)), ($base | q(0.75))], head_iqr: [($head | q(0.25)), ($head | q(0.75))],
	 base_range: [($base | min), ($base | max)], head_range: [($head | min), ($head | max)]}')

if [ -s "$perf" ]; then
	measured=$(jq -r '.base_sha' "$perf")
	[ "$measured" = "$base" ] ||
		die "$perf holds metrics measured against $measured, not $base: remove it to start over"
	jq --argjson m "$metric" --arg statistic "$statistic" \
		'.metrics = ([.metrics[] | select(.name != $m.name)] + [$m]) | if $statistic != "" then .statistic = $statistic else . end' \
		"$perf" >"$perf.tmp"
else
	jq -n --arg base "$base" --arg statistic "$statistic" --argjson m "$metric" '{base_sha: $base, statistic: $statistic, metrics: [$m]}' >"$perf.tmp"
fi
mv "$perf.tmp" "$perf"
echo "$metric"
