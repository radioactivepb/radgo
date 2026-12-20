#!/bin/bash
export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTOOLCHAIN=go1.26.12 GOTMPDIR=/root/work/net-gotmp GOFLAGS=-mod=mod
cd /root/work/net-wt
while read pkg fn; do
  echo "=== $pkg $fn" 
  timeout 200 go test -count=1 -run '^$' -fuzz "^$fn\$" -fuzztime 60s -parallel 1 ./$pkg 2>&1 | tail -4
done < /root/work/net-fuzz-targets2.txt
echo ALLDONE
