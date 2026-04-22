#!/usr/bin/env bash
# build.sh: build the [proof.ios] scheme for the order's simulator, install
# the app, launch it and wait until AXe can drive it. Run after `sim.sh up`.

# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$(dirname "$0")/lib.sh"

load_config
need xcodebuild
udid=$(current_udid)

if [ -n "$IOS_WORKSPACE" ]; then
	source_args=(-workspace "$WORKTREE/$IOS_WORKSPACE")
else
	source_args=(-project "$WORKTREE/$IOS_PROJECT")
fi
build_log="$WORK/build.log"

log "building scheme $IOS_SCHEME (log: $build_log)"
if ! xcodebuild build "${source_args[@]}" -scheme "$IOS_SCHEME" \
	-destination "id=$udid" -derivedDataPath "$DERIVED" \
	CODE_SIGNING_ALLOWED=NO >"$build_log" 2>&1; then
	tail -n 40 "$build_log" >&2
	die "xcodebuild failed; full log: $build_log"
fi

products="$DERIVED/Build/Products/Debug-iphonesimulator"
app=""
count=0
for candidate in "$products"/*.app; do
	[ -d "$candidate" ] || continue
	count=$((count + 1))
	app=$candidate
done
if [ "$count" -gt 1 ]; then
	app="$products/$IOS_SCHEME.app"
	[ -d "$app" ] || die "found several apps in $products and none is $IOS_SCHEME.app"
fi
[ "$count" -gt 0 ] || die "no .app in $products"

bundle_id=$IOS_BUNDLE_ID
if [ -z "$bundle_id" ]; then
	bundle_id=$(xcodebuild -showBuildSettings -json "${source_args[@]}" -scheme "$IOS_SCHEME" \
		-destination "id=$udid" -derivedDataPath "$DERIVED" 2>/dev/null |
		jq -r '[.[].buildSettings | select(.WRAPPER_EXTENSION == "app") | .PRODUCT_BUNDLE_IDENTIFIER // empty] | first // empty')
	[ -n "$bundle_id" ] || die "no PRODUCT_BUNDLE_IDENTIFIER in build settings; set [proof.ios] bundle_id"
fi
echo "$bundle_id" >"$WORK/bundle_id"

log "installing $(basename "$app") ($bundle_id)"
xcrun simctl install "$udid" "$app" || die "simctl install failed"
xcrun simctl launch "$udid" "$bundle_id" >/dev/null || die "simctl launch $bundle_id failed"
wait_axe_ready "$udid"
