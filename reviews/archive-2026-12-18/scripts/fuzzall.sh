#!/bin/bash
# usage: fuzzall.sh <repo dir> <log> <secs> <pkg patterns...>
export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTOOLCHAIN=go1.26.12 GOTMPDIR=/root/work/gotmp
cd $1; log=$2; secs=$3; shift 3
for d in "$@"; do
  for pkg in $(grep -rl "^func Fuzz" --include=*_test.go $d 2>/dev/null | xargs -n1 dirname | sort -u); do
    for fn in $(grep -h "^func Fuzz" $pkg/*_test.go | sed 's/func \(Fuzz[A-Za-z0-9_]*\).*/\1/' | sort -u); do
      out=$(timeout $((secs+120)) go test -run '^$' -fuzz "^$fn\$" -fuzztime ${secs}s -parallel 2 ./$pkg 2>&1 | tail -30)
      if echo "$out" | grep -q "^ok\|^PASS"; then echo "ok $pkg $fn" >> $log; else echo "FAIL $pkg $fn" >> $log; echo "$out" >> $log; fi
    done
  done
done
echo DONE >> $log
