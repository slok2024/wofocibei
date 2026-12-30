#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
for p in cbeta-zen.db.part1 cbeta-zen.db.part2; do
  if [ ! -f "$p" ]; then
    echo "Missing $p in current folder." >&2
    exit 1
  fi
done
echo "Merging cbeta-zen.db..."
cat cbeta-zen.db.part1 cbeta-zen.db.part2 > cbeta-zen.db
echo "Verifying SHA-256..."
if command -v sha256sum >/dev/null 2>&1; then
  ACTUAL=$(sha256sum cbeta-zen.db | awk '{print $1}')
else
  ACTUAL=$(shasum -a 256 cbeta-zen.db | awk '{print $1}')
fi
echo "Actual SHA-256: $ACTUAL"
if [ -f SHA256SUMS.txt ]; then
  EXPECT=$(awk '$2=="cbeta-zen.db"{print $1}' SHA256SUMS.txt)
  if [ "$ACTUAL" = "$EXPECT" ]; then
    echo "SHA-256 CHECK PASSED! Database is 100% intact."
  else
    echo "SHA-256 MISMATCH! Expected: $EXPECT" >&2
    exit 1
  fi
fi
echo "Done. You can now run ./CBETA-Zen-64.exe or open cbeta-zen.db with any SQLite client."
