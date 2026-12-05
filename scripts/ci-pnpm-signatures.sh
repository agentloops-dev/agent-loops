#!/bin/sh
# pnpm 12.18.0 retries requests for package metadata until the headers arrive.
# A timeout while reading the body is reported as an invalid signature (#8264).
# Retry once only if every reported failure is a metadata request timeout.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
report=$(mktemp)
trap 'rm -f "$report"' EXIT
trap 'exit 1' HUP INT TERM

if "$here/pnpm.sh" audit signatures --json >"$report"; then
	cat "$report"
	exit 0
else
	status=$?
fi
cat "$report"

if [ "$status" -ne 1 ] || ! jq -e '
	(.missing == []) and
	(.invalid | type == "array" and length > 0 and all(.[];
		.reason | startswith("Failed to request the packument endpoint (at ") and endswith("operation timed out")
	))
' "$report" >/dev/null; then
	exit "$status"
fi

echo "Registry metadata request timed out. Retrying the signature audit once." >&2
"$here/pnpm.sh" audit signatures
