# Clipper2 conformance vectors

`gen.cpp` writes `../bool.json`, `../offset.json` and `../minkowski.json`:
inputs made by a fixed pseudo-random generator and the results Clipper2
computes for them. `clipper2_test.go` in the geom package compares geom's
results with them by area and at sample points (not vertex by vertex:
Clipper2 rounds crossings to the nearest integer, geom snap-rounds them).

The JSON files are data produced by running Clipper2 (Boost Software
License 1.0), not Clipper2 source; no Clipper2 file is kept in this
repository. Each file names the Clipper2 version in its "source" field.

To rebuild them (needs a C++17 compiler and network access once; go test
never does this):

```
git clone --depth 1 --branch Clipper2_1.5.4 https://github.com/AngusJohnson/Clipper2.git /tmp/Clipper2
C2=/tmp/Clipper2/CPP/Clipper2Lib
g++ -O2 -std=c++17 -I $C2/include gen.cpp $C2/src/*.cpp -o /tmp/c2gen
/tmp/c2gen ..
```

Then run `go test -run Clipper2 ./radlib/math/geom` from the repository
root. A change of Clipper2 version or of gen.cpp changes the inputs too;
review the new files like any test data change.
