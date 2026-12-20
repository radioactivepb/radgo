#include "lcms2.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
static cmsHPROFILE open(const char* p) {
  if (!strcmp(p, "srgb")) return cmsCreate_sRGBProfile();
  if (!strcmp(p, "lab4")) return cmsCreateLab4Profile(NULL);
  if (!strcmp(p, "lab2")) return cmsCreateLab2Profile(NULL);
  if (!strcmp(p, "xyz")) return cmsCreateXYZProfile();
  return cmsOpenProfileFromFile(p, "r");
}
static void quiet(cmsContext c, cmsUInt32Number e, const char* t) {}
// usage: h src dst intent flags  ; stdin: count then values ; stdout: values
int main(int argc, char** argv) {
  cmsSetLogErrorHandler(quiet);
  cmsHPROFILE s = open(argv[1]), d = open(argv[2]);
  if (!s || !d) { printf("ERR open\n"); return 0; }
  int intent = atoi(argv[3]); int flags = atoi(argv[4]);
  // A first profile whose colour space is XYZ or Lab is entered through its
  // PCS (GetXFormColorSpaces), unless it is a device link.
  cmsColorSpaceSignature scs = cmsGetColorSpace(s);
  cmsUInt32Number fi = cmsFormatterForColorspaceOfProfile(s, 0, TRUE);
  if ((scs == cmsSigLabData || scs == cmsSigXYZData) && cmsGetDeviceClass(s) != cmsSigLinkClass)
    fi = cmsFormatterForPCSOfProfile(s, 0, TRUE);
  cmsUInt32Number fo;
  // output space: PCS if dst is abstract/link
  cmsProfileClassSignature dc = cmsGetDeviceClass(d);
  if (dc == cmsSigLinkClass || dc == cmsSigAbstractClass) fo = cmsFormatterForPCSOfProfile(d, 0, TRUE);
  else fo = cmsFormatterForColorspaceOfProfile(d, 0, TRUE);
  cmsUInt32Number fl = cmsFLAGS_NOOPTIMIZE | cmsFLAGS_NOCACHE;
  if (flags & 1) fl |= cmsFLAGS_BLACKPOINTCOMPENSATION;
  cmsHTRANSFORM x = cmsCreateTransform(s, fi, d, fo, intent, fl);
  if (!x) { printf("ERR xform\n"); return 0; }
  int ni = T_CHANNELS(fi), no = T_CHANNELS(fo);
  int n; if (scanf("%d", &n) != 1) return 1;
  double in[16], out[16];
  for (int k = 0; k < n; k++) {
    for (int i = 0; i < ni; i++) scanf("%lf", &in[i]);
    cmsDoTransform(x, in, out, 1);
    for (int i = 0; i < no; i++) printf("%.17g ", out[i]);
    printf("\n");
  }
  return 0;
}
