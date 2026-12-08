#!/usr/bin/env bash
# Checks every model in tla/ (#8912). Each <Model><Name>.cfg says what TLC must find on its
# "expect:" line: "pass", or the line TLC prints for the bug the config keeps (as
# "Invariant KeptWhileAsked is violated"). It fails when a config that must pass finds an
# error, or when a bug's config stops finding its bug.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
failed=0
for cfg in "$here"/*.cfg; do
  name=$(basename "$cfg" .cfg)
  model=""
  for tla in "$here"/*.tla; do
    m=$(basename "$tla" .tla)
    case "$name" in "$m"*) [ ${#m} -gt ${#model} ] && model=$m ;; esac
  done
  expect=$(sed -n 's/^\\\* expect: //p' "$cfg")
  if [ -z "$model" ] || [ -z "$expect" ]; then
    echo "FAIL $name: no model for it, or no expect: line"
    failed=1
    continue
  fi
  set +e
  out=$("$here/run.sh" "$model.tla" "$name.cfg" 2>&1)
  code=$?
  set -e
  if [ "$expect" = pass ]; then
    if [ $code -eq 0 ] && grep -q 'No error has been found' <<<"$out"; then
      echo "ok   $name: $(grep -E 'distinct states found' <<<"$out" | tail -1)"
    else
      echo "FAIL $name: must pass, TLC exited $code"
      echo "$out"
      failed=1
    fi
  elif [ $code -ne 0 ] && grep -qF "$expect" <<<"$out"; then
    echo "ok   $name: finds its bug ($expect)"
  else
    echo "FAIL $name: no longer finds \"$expect\" (TLC exited $code)"
    echo "$out"
    failed=1
  fi
done
exit $failed
