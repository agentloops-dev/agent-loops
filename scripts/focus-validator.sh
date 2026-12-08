#!/bin/sh
# Check the monthly statement's CSV (#5526) with the FinOps Foundation's FOCUS validator
# (focus-validator on PyPI, MIT, https://github.com/finopsfoundation/focus_validator), against
# FOCUS 1.3: Go/internal/spendreport's TestStatementFOCUSValidator, which `go test` skips
# without it.
#
#   scripts/focus-validator.sh
#
# It installs the pinned validator with uv in a venv of its own under the build cache, once.
# The validator reads focus_validator/rules/currency_codes.csv from its working folder, so it
# runs in a folder that has only that file. FOCUS 1.3's rule file comes from GitHub on the
# first run. Lease "build" first: it runs go test.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cache=${XDG_CACHE_HOME:-$HOME/.cache}/agent-loops/focus-validator
venv="$cache/venv-2.2.1"
if [ ! -x "$venv/bin/focus-validator" ]; then
	command -v uv >/dev/null || { echo "focus-validator.sh: needs uv (https://docs.astral.sh/uv/)" >&2; exit 2; }
	uv venv -q -p 3.13 "$venv"
	# pyarrow 19: the validator's numpy<2 pin does not load a newer pyarrow.
	VIRTUAL_ENV="$venv" uv pip install -q "focus-validator==2.2.1" "pyarrow==19.0.1"
fi
site=$("$venv/bin/python" -I -c 'import focus_validator, os; print(os.path.dirname(focus_validator.__file__))')
run="$cache/run"
mkdir -p "$run/focus_validator/rules"
cp "$site/rules/currency_codes.csv" "$run/focus_validator/rules/"
cd "$root/Go"
FOCUS_VALIDATOR="$venv/bin/focus-validator" FOCUS_VALIDATOR_DIR="$run" \
	exec ./scripts/go.sh test -count=1 -run '^TestStatementFOCUSValidator$' -v ./internal/spendreport/
