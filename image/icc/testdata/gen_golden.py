#!/usr/bin/env python3
"""Regenerate lcms.golden.txt from LittleCMS.

Build the harness against LittleCMS's source first:
  gcc -O2 -I lcms/include -I lcms/src lcms/src/*.c lcmsh.c -lm -o lcmsh
then run: python3 gen_golden.py ./lcmsh > lcms.golden.txt
Device values are 0..1 (CMYK 0..100 for LittleCMS), Lab is L*a*b*.
The float-*.icc profiles (floating-point DToB/BToD tags) were made by
genfloat.c with random curves, matrices and CLUTs.
"""
import glob, os, random, subprocess, sys

h = sys.argv[1]
here = os.path.dirname(os.path.abspath(__file__))
profiles = sorted(glob.glob(os.path.join(here, "*.icc")))
names = ["srgb"] + [os.path.basename(p) for p in profiles]
chans = {"CGATS001Compat-v2-micro.icc": 4, "sGrey-v4.icc": 1, "sGrey-v2-nano.icc": 1,
         "float-cmyk-xyz.icc": 4, "float-gray-lab.icc": 1, "float-2clr-xyz.icc": 2}
rng = random.Random(3)
for s in names:
    n = chans.get(s, 3)
    pix = [[0.0] * n, [1.0] * n, [0.5] * n, [0.01] * n]
    pix += [[rng.random() for _ in range(n)] for _ in range(4)]
    ink = 100.0 if n == 4 else 1.0
    dsts = ["srgb", "lab4", "CGATS001Compat-v2-micro.icc", "sGrey-v2-nano.icc"]
    if s == "srgb" or s.startswith("float-"):
        dsts.append("float-rgb-xyz.icc")  # exercises BToD tags
    for d in dsts:
        for intent in range(4):
            for flags in ((0, 1) if intent < 2 else (0,)):
                path = lambda x: x if x in ("srgb", "lab4") else os.path.join(here, x)
                inp = "%d\n" % len(pix) + "\n".join(" ".join("%.17g" % (v * ink) for v in p) for p in pix)
                r = subprocess.run([h, path(s), path(d), str(intent), str(flags)], input=inp.encode(), capture_output=True)
                lines = r.stdout.decode().strip().split("\n")
                if lines[0].startswith("ERR"):
                    print(f"{s}\t{d}\t{intent}\t{flags}\tERR")
                    continue
                for p, o in zip(pix, lines):
                    print(f"{s}\t{d}\t{intent}\t{flags}\t" + " ".join("%.17g" % v for v in p) + "\t" + " ".join("%.9g" % float(v) for v in o.split()))
