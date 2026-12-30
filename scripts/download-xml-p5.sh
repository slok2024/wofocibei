#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
OUT="${1:-xml-p5}"
if [ -d "$OUT" ]; then
  echo "Directory $OUT already exists."
  exit 0
fi
URL="https://codeload.github.com/cbeta-org/xml-p5/tar.gz/refs/heads/master"
echo "Downloading xml-p5 tarball (fast codeload)..."
curl -L --fail --retry 5 --retry-all-errors -C - -o xml-p5-master.tar.gz "$URL"
mkdir -p _xml_p5_tmp
tar -xzf xml-p5-master.tar.gz -C _xml_p5_tmp
mv _xml_p5_tmp/xml-p5-master "$OUT"
rm -rf _xml_p5_tmp xml-p5-master.tar.gz
echo "Extracted to $OUT"
