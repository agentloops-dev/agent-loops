#!/usr/bin/env bash
# Runs TLC on one model and config (#8912): tla/run.sh <Model>.tla <Config>.cfg [TLC options].
#
# TLC is the official TLA+ tools release v1.7.1, checked by its SHA-1 and kept in
# ${XDG_CACHE_HOME:-~/.cache}/tla. With Java on the PATH (CI), it runs there. With no
# local Java, it runs in a temporary container (docker run --rm) that has Java; Java is
# never installed here. The exit code is TLC's: 0 when every check passes, 12 for a
# safety violation, 13 for a liveness violation.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
version=v1.7.1
sha1=9416f74257aa50f250776db34964db7ec99e9883
image=eclipse-temurin:21-jre

if [ $# -lt 2 ]; then
  echo "usage: tla/run.sh <Model>.tla <Config>.cfg [TLC options]" >&2
  exit 2
fi
model=$(basename "$1")
config=$(basename "$2")
shift 2

cache=${XDG_CACHE_HOME:-$HOME/.cache}/tla
jar=$cache/tla2tools-$version.jar
if [ ! -f "$jar" ]; then
  mkdir -p "$cache"
  part=$(mktemp "$cache/download.XXXXXX")
  curl -fsSL "https://github.com/tlaplus/tlaplus/releases/download/$version/tla2tools.jar" -o "$part"
  if ! printf '%s  %s\n' "$sha1" "$part" | shasum -a 1 -c - >/dev/null; then
    rm -f "$part"
    echo "tla2tools.jar $version does not match its SHA-1" >&2
    exit 2
  fi
  mv "$part" "$jar"
fi

meta=$(mktemp -d)
trap 'rm -rf "$meta"' EXIT
tlc=(-XX:+UseParallelGC -cp /tla2tools.jar tlc2.TLC -workers 1 -deadlock -cleanup
  -metadir /meta -config "$config" "$@" "$model")

if java -version >/dev/null 2>&1; then
  cd "$here"
  tlc=("${tlc[@]/#\/tla2tools.jar/$jar}")
  tlc=("${tlc[@]/#\/meta/$meta}")
  exec java "${tlc[@]}"
fi
if ! command -v docker >/dev/null 2>&1; then
  echo "tla/run.sh needs Java or Docker" >&2
  exit 2
fi
exec docker run --rm -v "$here:/tla:ro" -v "$jar:/tla2tools.jar:ro" -v "$meta:/meta" -w /tla \
  "$image" java "${tlc[@]}"
