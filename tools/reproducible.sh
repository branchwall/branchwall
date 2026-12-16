#!/bin/sh
# Check that `make dist` is reproducible: copy the source tree (tracked and
# untracked, not ignored files) to two directories with different paths, build
# every dist binary in each with its own empty GOCACHE, and compare sha256.
#
#   make verify-reproducible            (passes VERSION, COMMIT, OFFICIAL, GO)
#   KEEP=1 make verify-reproducible     keep the build directories
#   REPRO_TMP=/some/dir                 where to build (default: mktemp -d)
#
# Exits 1 if any file differs. Needs git, GNU or BSD tar, and sha256sum or shasum.
set -eu

GO=${GO:-go}
VERSION=${VERSION:-dev}
COMMIT=${COMMIT:-}
OFFICIAL=${OFFICIAL:-}

if command -v sha256sum >/dev/null 2>&1; then SHA="sha256sum"; else SHA="shasum -a 256"; fi

root=$(git rev-parse --show-toplevel)
base=${REPRO_TMP:-$(mktemp -d 2>/dev/null || mktemp -d -t bw-repro)}
mkdir -p "$base"
base=$(cd "$base" && pwd)
# shellcheck disable=SC2317,SC2329 # called by the trap
cleanup() { [ -n "${KEEP:-}" ] || rm -rf "${base:?}/one" "${base:?}/second-copy"; }
trap cleanup EXIT INT TERM

echo "verify-reproducible: $VERSION ${COMMIT:-(no commit)} with $($GO env GOVERSION), in $base"

# Two different source paths (of different lengths) and two empty build caches:
# any path or cache leaking into a binary shows up as a hash difference.
for side in one second-copy; do
  src="$base/$side/src/branchwall-$side"
  rm -rf "${base:?}/$side"
  mkdir -p "$src" "$base/$side/gocache"
  # Files deleted from the work tree but still in the index are skipped.
  # shellcheck disable=SC2016 # $f is for the inner sh
  (cd "$root" && git ls-files -z --cached --others --exclude-standard) |
    (cd "$root" && xargs -0 sh -c 'for f; do [ -e "$f" ] && printf "%s\n" "$f"; done' sh) |
    (cd "$root" && tar -cf - -T -) | (cd "$src" && tar -xf -)
  echo "--- build $side"
  (cd "$src" && env GOCACHE="$base/$side/gocache" GOFLAGS= \
    make --no-print-directory dist GO="$GO" VERSION="$VERSION" COMMIT="$COMMIT" OFFICIAL="$OFFICIAL" >/dev/null)
done

a="$base/one/src/branchwall-one/dist"
b="$base/second-copy/src/branchwall-second-copy/dist"
status=0
echo "--- sha256"
for f in "$a"/branchwall-*; do
  name=${f##*/}
  ha=$($SHA "$f" | awk '{print $1}')
  if [ ! -f "$b/$name" ]; then
    echo "MISSING  $name (only in the first build)"; status=1; continue
  fi
  hb=$($SHA "$b/$name" | awk '{print $1}')
  if [ "$ha" = "$hb" ]; then
    echo "same     $ha  $name"
  else
    echo "DIFFERS  $name"; echo "           $ha"; echo "           $hb"; status=1
  fi
done
for f in "$b"/branchwall-*; do
  [ -f "$a/${f##*/}" ] || { echo "MISSING  ${f##*/} (only in the second build)"; status=1; }
done
cmp -s "$a/checksums.txt" "$b/checksums.txt" || { echo "DIFFERS  checksums.txt"; status=1; }

if [ $status -eq 0 ]; then
  echo "verify-reproducible: OK, every binary is byte-for-byte identical"
else
  KEEP=1
  echo "verify-reproducible: FAILED; builds kept in $base for inspection" >&2
fi
exit $status
