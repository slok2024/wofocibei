#!/usr/bin/env python3
"""Download and extract cbeta-org/xml-p5 tarball into ./xml-p5 (cross-platform)."""
import os
import shutil
import sys
import tarfile
import urllib.request

url = "https://codeload.github.com/cbeta-org/xml-p5/tar.gz/refs/heads/master"
target_dir = os.path.abspath(sys.argv[1] if len(sys.argv) > 1 else "xml-p5")
work_dir = os.path.dirname(target_dir)
os.makedirs(work_dir, exist_ok=True)
archive = os.path.join(work_dir, "xml-p5-master.tar.gz")
extract_tmp = os.path.join(work_dir, "_xml_p5_extract_tmp")

print(f"Downloading {url} ...")
print("The archive is large (~2 GB). Please keep this window open.")
with urllib.request.urlopen(url, timeout=60) as resp, open(archive, "wb") as out:
    shutil.copyfileobj(resp, out, length=1024 * 1024)

print("Extracting ... (do not close)")
os.makedirs(extract_tmp, exist_ok=True)
with tarfile.open(archive, "r:gz") as tf:
    tf.extractall(extract_tmp, filter="data")

inner = os.path.join(extract_tmp, "xml-p5-master")
if os.path.exists(target_dir):
    print(f"Target {target_dir} already exists. Aborting move to avoid overwrite.")
    sys.exit(1)
shutil.move(inner, target_dir)
shutil.rmtree(extract_tmp, ignore_errors=True)
try:
    os.remove(archive)
except OSError:
    pass
print(f"Done! xml-p5 is ready at: {target_dir}")
