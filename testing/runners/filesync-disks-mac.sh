#!/bin/bash
# Runs the folder sync tests (radlib/storage/filesync) on disk images with the
# file systems a Mac meets. Run it from the root of the repository. It leaves
# its images in a folder below /tmp, whose name it prints.
set -u
go=$(which go); work=$(mktemp -d /tmp/fsdisks.XXXXXX)
CGO_ENABLED=0 "$go" test -c -o "$work/fs.test" ./radlib/storage/filesync || exit 1
while IFS='|' read -r name fs; do
  img="$work/$name.dmg"; mnt="$work/$name"
  mkdir "$mnt"
  hdiutil create -quiet -size 300m -fs "$fs" -volname "FS$name" "$img" </dev/null || { echo "$name: no image"; continue; }
  hdiutil attach -quiet -nobrowse -mountpoint "$mnt" "$img" </dev/null || { echo "$name: not attached"; continue; }
  mkdir "$mnt/t"
  TMPDIR="$mnt/t" GOTMPDIR="$mnt/t" "$work/fs.test" -test.v -test.timeout 20m > "fs-$name.log" 2>&1 </dev/null
  code=$?
  echo "== $name: exit $code, $(grep -c -- '^--- PASS' "fs-$name.log") passed"
  grep -E -- '^--- (FAIL|SKIP)' "fs-$name.log"
  hdiutil detach -quiet "$mnt" || hdiutil detach -quiet -force "$mnt"
done <<'DISKS'
HFS|HFS+
APFSX|Case-sensitive APFS
EXFAT|ExFAT
FAT|MS-DOS FAT32
DISKS
echo "logs: $PWD/fs-*.log; test files: $work"
