#!/usr/bin/env bash
# none.sh: write the tests.json and tests.md for a project where detect.sh
# found no test runner, so the PR still shows that no tests ran.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

[ $# -eq 0 ] || die "usage: none.sh"
load_config
jq -n '{runner: "none", passed: 0, failed: 0, skipped: 0, duration_s: 0, coverage_pct: null,
	failures: [], note: "no test runner detected"}' | finish ""
