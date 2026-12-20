// genfloat writes random ICC v4 profiles with floating-point DToB0-3/BToD0-3
// tags (segmented curves, matrices, float CLUTs) for testing against
// LittleCMS. Build against LittleCMS: gcc -I lcms/include lcms/src/*.c
// genfloat.c -lm -o genfloat; run: ./genfloat <count> <seed> <dir>
// (SMOOTH=1 for smooth CLUTs). float-*.icc came from seeds 1 and 7.
#include "lcms2.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
static int smooth;
static void errh(cmsContext c, cmsUInt32Number e, const char* t) { fprintf(stderr, "LCMS: %s\n", t); }
static double rnd(void) { return rand() / (double)RAND_MAX; }
static cmsToneCurve* rcurve(void) {
  cmsCurveSegment seg[4]; memset(seg, 0, sizeof seg);
  int kind = smooth ? (rand() % 2) : rand() % 4;
  if (kind == 0) { // single formula over the whole line
    seg[0].x0 = -1e22f; seg[0].x1 = 1e22f; seg[0].Type = 6;
    seg[0].Params[0] = 0.5 + 2*rnd(); seg[0].Params[1] = 0.8 + 0.4*rnd(); seg[0].Params[2] = 0.05*rnd(); seg[0].Params[3] = 0.02*rnd();
    return cmsBuildSegmentedToneCurve(NULL, 1, seg);
  }
  // linear below 0, sampled or formula in 0..1, linear above 1
  seg[0].x0 = -1e22f; seg[0].x1 = 0; seg[0].Type = 6;
  seg[0].Params[0] = 1; seg[0].Params[1] = 1; seg[0].Params[2] = 0; seg[0].Params[3] = 0;
  seg[1].x0 = 0; seg[1].x1 = 1;
  float pts[64];
  if (kind == 1) {
    int n = 2 + rand() % 40; double g = 0.4 + 2*rnd();
    for (int i = 0; i < n; i++) pts[i] = (float)pow((i+1)/(double)n, g);
    seg[1].Type = 0; seg[1].nGridPoints = n; seg[1].SampledPoints = pts;
  } else if (kind == 2) {
    seg[1].Type = 7; seg[1].Params[0] = 0.5 + rnd(); seg[1].Params[1] = 0.3 + rnd(); seg[1].Params[2] = 1 + 5*rnd(); seg[1].Params[3] = 1 + rnd(); seg[1].Params[4] = 0.1*rnd();
  } else {
    seg[1].Type = 8; seg[1].Params[0] = 0.5 + rnd(); seg[1].Params[1] = 1.5 + rnd(); seg[1].Params[2] = 0.5 + rnd(); seg[1].Params[3] = -1 + rnd(); seg[1].Params[4] = -0.2*rnd();
  }
  seg[2].x0 = 1; seg[2].x1 = 1e22f; seg[2].Type = 6;
  seg[2].Params[0] = 1; seg[2].Params[1] = 1; seg[2].Params[2] = 0; seg[2].Params[3] = 0;
  return cmsBuildSegmentedToneCurve(NULL, 3, seg);
}
static cmsStage* curves(int n) {
  cmsToneCurve* c[16]; for (int i = 0; i < n; i++) c[i] = rcurve();
  cmsStage* s = cmsStageAllocToneCurves(NULL, n, c);
  for (int i = 0; i < n; i++) cmsFreeToneCurve(c[i]);
  return s;
}
static cmsStage* matrix(int in, int out, double scale) {
  double m[256], o[16];
  for (int i = 0; i < in*out; i++) m[i] = (rnd() * 1.2 - 0.1) * scale / in;
  for (int i = 0; i < out; i++) o[i] = (rnd() - 0.5) * 0.05 * scale;
  return cmsStageAllocMatrix(NULL, out, in, m, o);
}

static cmsStage* clut(int in, int out, double scale) {
  cmsUInt32Number g[16]; int n = 1;
  for (int i = 0; i < in; i++) { g[i] = (in > 3 ? 2 + rand() % 4 : 2 + rand() % 12); if (smooth) g[i] = in > 3 ? 5 : 9; n *= g[i]; }
  float* t = malloc(sizeof(float) * n * out);
  double w[16][16]; for (int o = 0; o < out; o++) for (int i = 0; i < in; i++) w[o][i] = rnd();
  for (int i = 0; i < n * out; i++) t[i] = (float)(rnd() * scale);
  if (smooth) for (int k = 0; k < n; k++) {
    double x[16]; int r = k;
    for (int i = in - 1; i >= 0; i--) { x[i] = (r % g[i]) / (double)(g[i] - 1); r /= g[i]; }
    for (int o = 0; o < out; o++) { double a = 0, ws = 0; for (int i = 0; i < in; i++) { a += w[o][i] * x[i] * x[i] * (3 - 2 * x[i]); ws += w[o][i]; } t[k * out + o] = (float)(scale * a / ws); }
  }
  cmsStage* s = cmsStageAllocCLutFloatGranular(NULL, g, in, out, t);
  free(t); return s;
}
// pipeline from nin to nout channels; output range scale
static cmsPipeline* pipe(int nin, int nout, double scale) {
  cmsPipeline* p = cmsPipelineAlloc(NULL, nin, nout);
  int shape = rand() % 4;
  cmsPipelineInsertStage(p, cmsAT_END, curves(nin));
  if (shape == 0) cmsPipelineInsertStage(p, cmsAT_END, matrix(nin, nout, scale));
  else if (shape == 1) cmsPipelineInsertStage(p, cmsAT_END, clut(nin, nout, scale));
  else if (shape == 2) { cmsPipelineInsertStage(p, cmsAT_END, clut(nin, 3, 1)); cmsPipelineInsertStage(p, cmsAT_END, matrix(3, nout, scale)); }
  else { cmsPipelineInsertStage(p, cmsAT_END, matrix(nin, 3, 1)); cmsPipelineInsertStage(p, cmsAT_END, curves(3)); cmsPipelineInsertStage(p, cmsAT_END, clut(3, nout, scale)); }
  if (rand() % 2) cmsPipelineInsertStage(p, cmsAT_END, curves(nout));
  return p;
}
int main(int argc, char** argv) {
  cmsSetLogErrorHandler(errh);
  int N = atoi(argv[1]); srand(atoi(argv[2])); smooth = getenv("SMOOTH") != NULL;
  cmsColorSpaceSignature sp[] = {cmsSigRgbData, cmsSigCmykData, cmsSigGrayData, cmsSigLabData, cmsSigXYZData, cmsSig2colorData, cmsSig5colorData};
  int ch[] = {3, 4, 1, 3, 3, 2, 5};
  for (int k = 0; k < N; k++) {
    int si = rand() % 7, pcsLab = rand() % 2;
    cmsHPROFILE h = cmsCreateProfilePlaceholder(NULL);
    cmsSetProfileVersion(h, 4.3);
    cmsSetDeviceClass(h, rand() % 3 == 0 ? cmsSigOutputClass : cmsSigInputClass);
    cmsSetColorSpace(h, sp[si]);
    cmsSetPCS(h, pcsLab ? cmsSigLabData : cmsSigXYZData);
    cmsWriteTag(h, cmsSigMediaWhitePointTag, cmsD50_XYZ());
    double pcsScale = pcsLab ? 100 : 1; // Lab: L up to 100; a/b use a narrower scale via offsets
    for (int i = 0; i < 4; i++) {
      if (i > 0 && rand() % 2) continue;
      cmsPipeline* a = pipe(ch[si], 3, pcsLab ? 1 : 1);
      if (pcsLab) { // map 0..1 outputs to L 0..100, a,b -60..60
        double m[9] = {100,0,0, 0,120,0, 0,0,120}, o[3] = {0,-60,-60};
        cmsPipelineInsertStage(a, cmsAT_END, cmsStageAllocMatrix(NULL, 3, 3, m, o));
      }
      cmsWriteTag(h, (cmsTagSignature)(cmsSigDToB0Tag + i), a); cmsPipelineFree(a);
      cmsPipeline* b = cmsPipelineAlloc(NULL, 3, ch[si]);
      if (pcsLab) {
        double m[9] = {0.01,0,0, 0,1/120.0,0, 0,0,1/120.0}, o[3] = {0,0.5,0.5};
        cmsPipelineInsertStage(b, cmsAT_END, cmsStageAllocMatrix(NULL, 3, 3, m, o));
      }
      cmsPipeline* b2 = pipe(3, ch[si], 1);
      cmsPipelineCat(b, b2); cmsPipelineFree(b2);
      cmsWriteTag(h, (cmsTagSignature)(cmsSigBToD0Tag + i), b); cmsPipelineFree(b);
    }
    char name[256]; snprintf(name, sizeof name, "%s/mpe%03d.icc", argv[3], k);
    if (!cmsSaveProfileToFile(h, name)) fprintf(stderr, "save %d failed\n", k);
    cmsCloseProfile(h);
  }
  return 0;
}
