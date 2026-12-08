#!/bin/bash
# scripts/asc-submit.swift must tell a 409 that means the version is already in the review
# submission from a 409 that refuses the version (#8826). Canned replies only. The run has
# no key, a private HOME and no network, so it cannot submit to App Store Connect.
#
#   lint/swift/asc-submit-selftest.sh
#
# Run by swift-lint:lint, on the Mac (it compiles the script).
set -euo pipefail

root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/home"
failed=0

# The calls every run makes before the review item: the build, the version, its build, the
# open submission. Each case adds what follows.
common=$(cat <<'EOF'
{"status": 200, "body": {"data": [{"type": "builds", "id": "build-1", "attributes": {"version": "30"}}]}},
{"status": 200, "body": {"data": [{"type": "appStoreVersions", "id": "ver-1"}]}},
{"status": 200, "body": {"data": {}}},
{"status": 200, "body": {"data": [{"type": "reviewSubmissions", "id": "sub-1"}]}},
EOF
)

write_replies() {
	{
		printf '[\n%s' "$common"
		printf '%s\n]\n' "$1"
	} >"$2"
}

# App Store Connect refused the version. The submission has no item for it.
write_replies "$(cat <<'EOF'
{"status": 409, "body": {"errors": [{"status": "409", "code": "ENTITY_ERROR.ATTRIBUTE.REQUIRED", "title": "An attribute value is required", "detail": "You must provide a value for the attribute 'description'."}]}},
{"status": 200, "body": {"data": []}}
EOF
)" "$work/refused-empty.json"

# The same 409, and the submission's only item is a different version.
write_replies "$(cat <<'EOF'
{"status": 409, "body": {"errors": [{"status": "409", "code": "ENTITY_ERROR.ATTRIBUTE.REQUIRED", "title": "An attribute value is required", "detail": "You must provide a screenshot for the locale en-US."}]}},
{"status": 200, "body": {"data": [{"type": "reviewSubmissionItems", "id": "item-other", "relationships": {"appStoreVersion": {"data": {"type": "appStoreVersions", "id": "other-version"}}}}]}}
EOF
)" "$work/refused-other.json"

# The version is already in the submission, from a run that stopped before it submitted.
write_replies "$(cat <<'EOF'
{"status": 409, "body": {"errors": [{"status": "409", "code": "STATE_ERROR", "detail": "The version is already in this review submission."}]}},
{"status": 200, "body": {"data": [{"type": "reviewSubmissionItems", "id": "item-1", "relationships": {"appStoreVersion": {"data": {"type": "appStoreVersions", "id": "ver-1"}}}}]}},
{"status": 200, "body": {"data": {"type": "reviewSubmissions", "id": "sub-1", "attributes": {"submitted": true}}}}
EOF
)" "$work/already.json"

# The item was added. There is no 409 and no need to read the items.
write_replies "$(cat <<'EOF'
{"status": 201, "body": {"data": {"type": "reviewSubmissionItems", "id": "item-1", "relationships": {"appStoreVersion": {"data": {"type": "appStoreVersions", "id": "ver-1"}}}}}},
{"status": 200, "body": {"data": {"type": "reviewSubmissions", "id": "sub-1", "attributes": {"submitted": true}}}}
EOF
)" "$work/added.json"

xcrun --sdk macosx swiftc -warnings-as-errors -o "$work/asc-submit" "$root/scripts/asc-submit.swift"

# run NAME REPLIES EXIT
# Leaves the log, stdout and stderr in $work/$NAME.*.
run_case() {
	local name=$1 replies=$2 want=$3
	local log out err code=0
	log=$work/$name.log
	out=$work/$name.out
	err=$work/$name.err
	: >"$log"
	set +e
	sandbox-exec -p '(version 1)(allow default)(deny network*)' \
		env -u ASC_KEY_ID -u ASC_ISSUER_ID -u ASC_KEY_PATH -u ASC_KEY_P8 -u WHATS_NEW \
			HOME="$work/home" \
			ASC_SUBMIT_REPLIES="$replies" \
			ASC_SUBMIT_LOG="$log" \
			"$work/asc-submit" 0.20.0 >"$out" 2>"$err"
	code=$?
	set -e
	if [[ $code -ne $want ]]; then
		echo "asc-submit-selftest: $name exited $code, want $want" >&2
		echo "--- stdout ---" >&2
		cat "$out" >&2
		echo "--- stderr ---" >&2
		cat "$err" >&2
		failed=1
	fi
}

# say NAME: the stderr is Apple's reason for the item, and the submission was not submitted.
say_refused() {
	local name=$1 detail=$2
	local err=$work/$name.err log=$work/$name.log out=$work/$name.out
	if ! grep -q "POST /v1/reviewSubmissionItems: App Store Connect said 409:" "$err" ||
		! grep -q "$detail" "$err"; then
		echo "asc-submit-selftest: $name did not print App Store Connect's reason" >&2
		cat "$err" >&2
		failed=1
	fi
	if grep -q "PATCH /v1/reviewSubmissions" "$err"; then
		echo "asc-submit-selftest: $name stopped on the submit, not the item" >&2
		cat "$err" >&2
		failed=1
	fi
	if grep -q "submitted for App Review" "$out"; then
		echo "asc-submit-selftest: $name said it submitted" >&2
		cat "$out" >&2
		failed=1
	fi
	python3 - "$log" "$name" <<'PY' || failed=1
import json, sys
log, name = sys.argv[1], sys.argv[2]
rows = [json.loads(line) for line in open(log) if line.strip()]
paths = [(r["method"], r["path"]) for r in rows]
if ("GET", "/v1/reviewSubmissions/sub-1/items") not in paths:
    print(f"asc-submit-selftest: {name} did not read the submission's items", file=sys.stderr)
    print(paths, file=sys.stderr)
    sys.exit(1)
for r in rows:
    if r["method"] == "PATCH" and r["path"] == "/v1/reviewSubmissions/sub-1":
        print(f"asc-submit-selftest: {name} submitted an empty review submission", file=sys.stderr)
        print(r, file=sys.stderr)
        sys.exit(1)
PY
}

# say NAME: the version was submitted, and stderr is empty.
say_submitted() {
	local name=$1 want_items=$2
	local log=$work/$name.log out=$work/$name.out err=$work/$name.err
	if [[ -s $err ]]; then
		echo "asc-submit-selftest: $name wrote to stderr" >&2
		cat "$err" >&2
		failed=1
	fi
	local last
	last=$(tail -n 1 "$out")
	if [[ $last != 30 ]] || ! grep -q "submitted for App Review" "$out"; then
		echo "asc-submit-selftest: $name did not submit build 30" >&2
		cat "$out" >&2
		failed=1
	fi
	python3 - "$log" "$name" "$want_items" <<'PY' || failed=1
import json, sys
log, name, want_items = sys.argv[1], sys.argv[2], sys.argv[3] == "yes"
rows = [json.loads(line) for line in open(log) if line.strip()]
paths = [(r["method"], r["path"]) for r in rows]
saw_items = ("GET", "/v1/reviewSubmissions/sub-1/items") in paths
if saw_items != want_items:
    print(f"asc-submit-selftest: {name} items read was {saw_items}, want {want_items}", file=sys.stderr)
    print(paths, file=sys.stderr)
    sys.exit(1)
submitted = False
for r in rows:
    body = json.dumps(r.get("body", {}))
    if r["method"] == "PATCH" and r["path"] == "/v1/reviewSubmissions/sub-1" and '"submitted": true' in body:
        submitted = True
if not submitted:
    print(f"asc-submit-selftest: {name} did not send submitted true", file=sys.stderr)
    print(paths, file=sys.stderr)
    sys.exit(1)
PY
}

command -v sandbox-exec >/dev/null || { echo "asc-submit-selftest: no sandbox-exec" >&2; exit 1; }

run_case refused-empty "$work/refused-empty.json" 1
run_case refused-other "$work/refused-other.json" 1
run_case already "$work/already.json" 0
run_case added "$work/added.json" 0

say_refused refused-empty "attribute 'description'"
say_refused refused-other "screenshot for the locale en-US"
say_submitted already yes
say_submitted added no

if [[ $failed -ne 0 ]]; then
	echo "asc-submit-selftest: failed" >&2
	exit 1
fi
echo "asc-submit-selftest: ok"
