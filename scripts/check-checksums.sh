#!/usr/bin/env bash
# check-checksums.sh DIR FILE...
# Succeeds only when DIR/checksums.txt lists each FILE exactly once and every
# one of those files in DIR matches its listed sha256. A file that is missing
# from the manifest, or listed twice, fails: `sha256sum --ignore-missing`
# would pass over the first and the second line could hide which hash counts.
set -euo pipefail

dir=${1:?directory holding checksums.txt and the files}
shift
[ "$#" -gt 0 ] || { echo "check-checksums: no files named" >&2; exit 2; }

manifest="$dir/checksums.txt"
[ -f "$manifest" ] || { echo "check-checksums: $manifest is missing" >&2; exit 1; }

picked=$(mktemp)
trap 'rm -f "$picked"' EXIT
for f in "$@"; do
  n=$(awk -v f="$f" '$2 == f' "$manifest" | wc -l)
  if [ "$n" -ne 1 ]; then
    echo "check-checksums: checksums.txt lists $f $n times, expected once" >&2
    exit 1
  fi
  awk -v f="$f" '$2 == f' "$manifest" >> "$picked"
done
(cd "$dir" && sha256sum --check --strict --quiet "$picked")
