// avifh: reference harness for image/avif tests (built against libavif
// with -DAVIF_LIBYUV=OFF so YUV->RGB uses libavif's built-in converters).
// Usage: avifh file.avif outprefix depth
// Prints one line per frame: "frame i w h depth alphaPresent durationMs"
// and writes outprefix.i.rgba (RGBA, 8-bit or 16-bit little endian).
#include <avif/avif.h>
#include <stdio.h>
#include <stdlib.h>
int main(int argc, char **argv) {
  if (argc < 4) return 2;
  int depth = atoi(argv[3]);
  avifDecoder *d = avifDecoderCreate();
  if (argc > 4) d->strictFlags = AVIF_STRICT_DISABLED;
  avifResult r = avifDecoderSetIOFile(d, argv[1]);
  if (r == AVIF_RESULT_OK) r = avifDecoderParse(d);
  if (r != AVIF_RESULT_OK) { printf("error parse %s\n", avifResultToString(r)); return 1; }
  printf("info count %d rep %d irot %d imir %d clap %d tf %d\n", d->imageCount, d->repetitionCount,
         d->image->transformFlags & AVIF_TRANSFORM_IROT ? d->image->irot.angle : -1,
         d->image->transformFlags & AVIF_TRANSFORM_IMIR ? d->image->imir.axis : -1,
         (d->image->transformFlags & AVIF_TRANSFORM_CLAP) != 0, d->image->transformFlags);
  for (int i = 0; (r = avifDecoderNextImage(d)) == AVIF_RESULT_OK; i++) {
    avifRGBImage rgb;
    avifRGBImageSetDefaults(&rgb, d->image);
    rgb.depth = depth;
    rgb.format = AVIF_RGB_FORMAT_RGBA;
    if (avifRGBImageAllocatePixels(&rgb) != AVIF_RESULT_OK) return 3;
    avifResult cr = avifImageYUVToRGB(d->image, &rgb);
    if (cr != AVIF_RESULT_OK) { printf("error convert %s\n", avifResultToString(cr)); return 1; }
    printf("frame %d %u %u %u %d %d %.0f prem %d range %d cicp %d %d %d yuv %d\n", i, rgb.width, rgb.height, d->image->depth,
           d->image->alphaPlane != NULL, d->image->yuvRange, d->imageTiming.duration * 1000, d->image->alphaPremultiplied, d->image->yuvRange,
           d->image->colorPrimaries, d->image->transferCharacteristics, d->image->matrixCoefficients, d->image->yuvFormat);
    char name[4096];
    snprintf(name, sizeof name, "%s.%d.rgba", argv[2], i);
    FILE *f = fopen(name, "wb");
    for (uint32_t y = 0; y < rgb.height; y++) fwrite(rgb.pixels + y * rgb.rowBytes, 1, rgb.width * 4 * (depth > 8 ? 2 : 1), f);
    fclose(f);
    avifRGBImageFreePixels(&rgb);
  }
  if (r != AVIF_RESULT_NO_IMAGES_REMAINING) printf("error decode %s %s\n", avifResultToString(r), d->diag.error);
  avifDecoderDestroy(d);
  return 0;
}
