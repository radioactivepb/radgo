// gen.cpp writes the Clipper2 conformance vectors for radlib/math/geom.
// See README.md in this directory for how to build and run it. It is
// never built by go test.
#include <algorithm>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <string>
#include <vector>

#include "clipper2/clipper.h"
#include "clipper2/clipper.minkowski.h"
#include "clipper2/clipper.version.h"

using namespace Clipper2Lib;

static uint64_t state = 0x2545F4914F6CDD1DULL;

static int64_t rnd(int64_t n) {
  state = state * 6364136223846793005ULL + 1442695040888963407ULL;
  return (int64_t)((state >> 33) % (uint64_t)n);
}

// A ring of n points in [x0, x0+size) x [y0, y0+size): random points, or
// points around the centre sorted by angle (a star, usually simple).
static Path64 ring(int n, int64_t x0, int64_t y0, int64_t size, bool star) {
  Path64 p;
  for (int i = 0; i < n; i++) {
    if (star) {
      double a = 2 * 3.14159265358979 * i / n;
      double r = size / 2.0 * (0.3 + 0.7 * rnd(1000) / 1000.0);
      p.push_back(Point64(x0 + size / 2 + (int64_t)(r * cos(a)), y0 + size / 2 + (int64_t)(r * sin(a))));
    } else {
      p.push_back(Point64(x0 + rnd(size), y0 + rnd(size)));
    }
  }
  return p;
}

static std::string pathJSON(const Path64& p) {
  std::string s = "[";
  for (size_t i = 0; i < p.size(); i++) {
    if (i) s += ",";
    s += std::to_string(p[i].x) + "," + std::to_string(p[i].y);
  }
  return s + "]";
}

static std::string pathsJSON(const Paths64& ps) {
  std::string s = "[";
  for (size_t i = 0; i < ps.size(); i++) {
    if (i) s += ",";
    s += pathJSON(ps[i]);
  }
  return s + "]";
}

static const char* ruleName[] = {"evenodd", "nonzero", "positive", "negative"};
static const char* joinName[] = {"square", "bevel", "round", "miter"};
static const char* endName[] = {"polygon", "joined", "butt", "square", "round"};

static void header(FILE* f) {
  fprintf(f, "{\"source\": \"Clipper2 %s (tag Clipper2_%s), testdata/clipper2/gen/gen.cpp\",\n \"cases\": [\n", CLIPPER2_VERSION, CLIPPER2_VERSION);
}

int main(int argc, char** argv) {
  std::string dir = argc > 1 ? argv[1] : ".";
  // Booleans: every operation under every fill rule, three inputs each.
  FILE* f = fopen((dir + "/bool.json").c_str(), "w");
  header(f);
  const ClipType ops[] = {ClipType::Union, ClipType::Intersection, ClipType::Difference, ClipType::Xor};
  const char* opName[] = {"union", "intersection", "difference", "xor"};
  bool first = true;
  for (int o = 0; o < 4; o++) {
    for (int r = 0; r < 4; r++) {
      for (int k = 0; k < 3; k++) {
        Paths64 subj, clip;
        int ns = 1 + rnd(3), nc = 1 + rnd(3);
        for (int i = 0; i < ns; i++) subj.push_back(ring(4 + rnd(12), rnd(400), rnd(400), 200 + rnd(400), k != 1));
        for (int i = 0; i < nc; i++) clip.push_back(ring(4 + rnd(12), rnd(400), rnd(400), 200 + rnd(400), k != 2));
        Paths64 res = BooleanOp(ops[o], (FillRule)r, subj, clip);
        fprintf(f, "%s  {\"name\": \"%s %s %d\", \"op\": \"%s\", \"rule\": \"%s\",\n   \"subject\": %s,\n   \"clip\": %s,\n   \"result\": %s}",
                first ? "" : ",\n", opName[o], ruleName[r], k, opName[o], ruleName[r],
                pathsJSON(subj).c_str(), pathsJSON(clip).c_str(), pathsJSON(res).c_str());
        first = false;
      }
    }
  }
  fprintf(f, "\n]}\n");
  fclose(f);

  // Offsets: closed polygons with each join and both signs of delta, and
  // open paths with each end style. Arc tolerance 0.25 for both sides.
  f = fopen((dir + "/offset.json").c_str(), "w");
  header(f);
  first = true;
  for (int j = 0; j < 4; j++) {
    for (int s = 0; s < 2; s++) {
      for (int k = 0; k < 2; k++) {
        Paths64 in;
        int64_t size = 400 + rnd(400);
        in.push_back(ring(5 + rnd(10), 0, 0, size, true));
        if (k == 1) {
          // The star's edges stay more than 0.8 * 0.3 * size/2 from its
          // centre, so a hole of radius 30 there is inside.
          Path64 hole = ring(4 + rnd(4), size / 2 - 30, size / 2 - 30, 60, true);
          std::reverse(hole.begin(), hole.end());
          in.push_back(hole);
        }
        double delta = s == 0 ? 10 + rnd(30) : -(5 + rnd(15));
        Paths64 res = InflatePaths(in, delta, (JoinType)j, EndType::Polygon, 2.0, 0.25);
        fprintf(f, "%s  {\"name\": \"polygon %s %g %d\", \"delta\": %g, \"join\": \"%s\", \"end\": \"polygon\", \"miter\": 2, \"arc\": 0.25,\n   \"input\": %s,\n   \"result\": %s}",
                first ? "" : ",\n", joinName[j], delta, k, delta, joinName[j], pathsJSON(in).c_str(), pathsJSON(res).c_str());
        first = false;
      }
    }
  }
  const EndType ends[] = {EndType::Butt, EndType::Square, EndType::Round, EndType::Joined};
  for (int e = 0; e < 4; e++) {
    for (int j = 0; j < 4; j++) {
      Paths64 in;
      in.push_back(ring(3 + rnd(6), 0, 0, 600, false));
      double delta = 5 + rnd(25);
      Paths64 res = InflatePaths(in, delta, (JoinType)j, ends[e], 2.0, 0.25);
      fprintf(f, ",\n  {\"name\": \"polyline %s %s\", \"delta\": %g, \"join\": \"%s\", \"end\": \"%s\", \"miter\": 2, \"arc\": 0.25,\n   \"input\": %s,\n   \"result\": %s}",
              endName[(int)ends[e]], joinName[j], delta, joinName[j], endName[(int)ends[e]], pathsJSON(in).c_str(), pathsJSON(res).c_str());
    }
  }
  fprintf(f, "\n]}\n");
  fclose(f);

  // Minkowski sweeps of a small pattern along an open path whose ends are
  // further apart than the pattern is wide (Clipper2 sweeps only the
  // pattern's boundary, which then covers the whole swept area).
  f = fopen((dir + "/minkowski.json").c_str(), "w");
  header(f);
  first = true;
  for (int k = 0; k < 8; k++) {
    Path64 pattern = ring(3 + rnd(6), -20, -20, 40, k % 2 == 0);
    Path64 path = ring(2 + rnd(6), 0, 0, 500, false);
    path.push_back(Point64(path[0].x + 100 + rnd(100), path[0].y + 100));
    Paths64 res = MinkowskiSum(pattern, path, false);
    fprintf(f, "%s  {\"name\": \"sweep %d\", \"pattern\": %s,\n   \"path\": %s,\n   \"result\": %s}",
            first ? "" : ",\n", k, pathJSON(pattern).c_str(), pathJSON(path).c_str(), pathsJSON(res).c_str());
    first = false;
  }
  fprintf(f, "\n]}\n");
  fclose(f);
  return 0;
}
