#!/bin/sh
# Fetches the resvg SVG test suite (Apache-2.0, ~1800 single-feature tests)
# into svg/testdata/resvg, pinned to COMMIT. Only crates/resvg/tests is
# checked out (SVGs, resvg's own PNGs, the fonts and images they use). The
# directory is gitignored; see tools/svgsuite/README.md.
set -eu
COMMIT=${COMMIT:-e627252fd9378872e71ec69b0dd1511d2200e744}
root=$(cd "$(dirname "$0")/../.." && pwd)
dst="$root/svg/testdata/resvg"
if [ ! -d "$dst/.git" ]; then
  git clone --filter=blob:none --no-checkout https://github.com/linebender/resvg.git "$dst"
fi
cd "$dst"
git sparse-checkout set crates/resvg/tests
git fetch --filter=blob:none origin "$COMMIT"
git checkout -q "$COMMIT"
echo "resvg suite at $(git rev-parse --short HEAD) in $dst"
