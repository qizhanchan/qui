#!/bin/sh
# Runs the CSS engine audit with Codex CLI, one read-only session per module.
# Usage: docs/audit/run.sh [module-number ...]   (default: all)
# Reports: docs/audit/reports/NN-*.md; logs: docs/audit/reports/NN-*.log
set -u
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd) # the directory holding qui and q-browser
mkdir -p "$here/reports"
mods=${*:-01 02 03 04 05 06}
for n in $mods; do
  brief=$(ls "$here"/briefs/"$n"-*.md)
  name=$(basename "$brief" .md)
  (
    cat "$here/briefs/00-common.md" "$brief" |
      codex exec -C "$root" -s read-only --skip-git-repo-check \
        -o "$here/reports/$name.md" - > "$here/reports/$name.log" 2>&1
    echo "$name exit $?" >> "$here/reports/status.txt"
  ) &
done
wait
