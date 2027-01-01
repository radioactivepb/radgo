// gen makes the clips that ffmpeg's command line cannot, through libaom's
// public API. It is not part of the tests; to remake a clip:
//
//	gcc -O2 gen.c -laom -lm -o gen && ./gen superres superres.ivf
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <aom/aom_encoder.h>
#include <aom/aomcx.h>

#define W 192
#define H 128

static void die(const char *what, aom_codec_ctx_t *c) {
  fprintf(stderr, "%s: %s %s\n", what, aom_codec_error(c),
          aom_codec_error_detail(c) ? aom_codec_error_detail(c) : "");
  exit(1);
}

static void le(FILE *f, unsigned long long v, int n) {
  for (int i = 0; i < n; i++) fputc((int)(v >> (8 * i)) & 255, f);
}

// fill draws blobs that turn and grow slowly.
static void fill(aom_image_t *img, int n) {
  double a = 0.012 * n, s = 1.0 + 0.008 * n;
  for (int p = 0; p < 3; p++) {
    int sub = p ? 1 : 0;
    int w = (img->d_w + sub) >> sub, h = (img->d_h + sub) >> sub;
    for (int y = 0; y < h; y++)
      for (int x = 0; x < w; x++) {
        double cx = (x << sub) - img->d_w / 2.0, cy = (y << sub) - img->d_h / 2.0;
        double u = s * (cos(a) * cx - sin(a) * cy), v = s * (sin(a) * cx + cos(a) * cy);
        double t = sin(u / 7.0) * cos(v / 9.0) + sin((u + v) / 17.0);
        img->planes[p][y * img->stride[p] + x] =
            (unsigned char)(p ? 128 + t * 20 * p : 128 + t * 55);
      }
  }
}

int main(int argc, char **argv) {
  if (argc != 3) return 2;
  const char *mode = argv[1];
  int realtime = !strcmp(mode, "svc") || !strcmp(mode, "sframe");
  int svc = !strcmp(mode, "svc");
  int layers = svc ? 2 : 1;
  int frames = !strcmp(mode, "fwdkf") ? 26 : 10;

  aom_codec_enc_cfg_t cfg;
  aom_codec_ctx_t c;
  aom_codec_iface_t *av1 = aom_codec_av1_cx();
  if (aom_codec_enc_config_default(av1, &cfg, realtime ? AOM_USAGE_REALTIME : AOM_USAGE_GOOD_QUALITY)) return 1;
  cfg.g_w = W;
  cfg.g_h = H;
  cfg.g_timebase.num = 1;
  cfg.g_timebase.den = 30;
  cfg.g_threads = 1;
  cfg.g_lag_in_frames = realtime ? 0 : 19;
  cfg.rc_end_usage = realtime ? AOM_CBR : AOM_VBR;
  cfg.rc_target_bitrate = 60;
  cfg.kf_max_dist = 1000;
  if (!strcmp(mode, "superres")) {
    cfg.rc_superres_mode = AOM_SUPERRES_FIXED;
    cfg.rc_superres_denominator = 13;
    cfg.rc_superres_kf_denominator = 11;
  }
  if (!strcmp(mode, "resize")) cfg.rc_resize_mode = 2;  // random
  if (!strcmp(mode, "fwdkf")) {
    cfg.fwd_kf_enabled = 1;
    cfg.kf_min_dist = cfg.kf_max_dist = 12;
  }

  if (aom_codec_enc_init(&c, av1, &cfg, 0)) die("init", &c);
  if (aom_codec_control(&c, AOME_SET_CPUUSED, realtime ? 9 : 6)) die("cpuused", &c);
  if (svc) {
    aom_svc_params_t p;
    memset(&p, 0, sizeof(p));
    p.number_spatial_layers = 2;
    p.number_temporal_layers = 1;
    p.scaling_factor_num[0] = 1;
    p.scaling_factor_den[0] = 2;
    p.scaling_factor_num[1] = 1;
    p.scaling_factor_den[1] = 1;
    for (int i = 0; i < 2; i++) {
      p.max_quantizers[i] = 52;
      p.min_quantizers[i] = 2;
      p.layer_target_bitrate[i] = 30 + 30 * i;
    }
    p.framerate_factor[0] = 1;
    if (aom_codec_control(&c, AV1E_SET_SVC_PARAMS, &p)) die("svc", &c);
  }

  aom_image_t img;
  if (!aom_img_alloc(&img, AOM_IMG_FMT_I420, W, H, 16)) return 1;
  FILE *f = fopen(argv[2], "wb");
  if (!f) return 1;
  fwrite("DKIF", 1, 4, f);
  le(f, 0, 2);
  le(f, 32, 2);
  fwrite("AV01", 1, 4, f);
  le(f, W, 2);
  le(f, H, 2);
  le(f, 30, 4);
  le(f, 1, 4);
  le(f, 0, 8);

  // A temporal unit is what the encoder gives for one time stamp.
  unsigned char *tu = NULL;
  size_t len = 0;
  aom_codec_pts_t tu_pts = 0;
  for (int n = 0, flushed = 0; !flushed; n++) {
    int input = n < frames;
    for (int l = 0; l < (input ? layers : 1); l++) {
      // Two switch frames.
      int flags = !strcmp(mode, "sframe") && (n == 4 || n == 7) ? AOM_EFLAG_SET_S_FRAME : 0;
      if (input) fill(&img, n);
      if (svc) {
        aom_svc_layer_id_t id = {l, 0};
        aom_svc_ref_frame_config_t r;
        memset(&r, 0, sizeof(r));
        for (int i = 0; i < 7; i++) r.ref_idx[i] = l;
        r.ref_idx[3] = 0;  // golden: the layer below
        if (n > 0) r.reference[0] = 1;
        if (l > 0) r.reference[3] = 1;
        r.refresh[l] = 1;
        if (aom_codec_control(&c, AV1E_SET_SVC_LAYER_ID, &id)) die("layer", &c);
        if (aom_codec_control(&c, AV1E_SET_SVC_REF_FRAME_CONFIG, &r)) die("refs", &c);
      }
      // The layers of a picture share its time stamp.
      if (aom_codec_encode(&c, input ? &img : NULL, n, 1, flags)) die("encode", &c);
      aom_codec_iter_t it = NULL;
      const aom_codec_cx_pkt_t *pkt;
      int got = 0;
      while ((pkt = aom_codec_get_cx_data(&c, &it))) {
        if (pkt->kind != AOM_CODEC_CX_FRAME_PKT) continue;
        got = 1;
        if (len && pkt->data.frame.pts != tu_pts) {
          le(f, len, 4);
          le(f, (unsigned long long)tu_pts, 8);
          fwrite(tu, 1, len, f);
          len = 0;
        }
        tu_pts = pkt->data.frame.pts;
        tu = realloc(tu, len + pkt->data.frame.sz);
        memcpy(tu + len, pkt->data.frame.buf, pkt->data.frame.sz);
        len += pkt->data.frame.sz;
      }
      if (!input && !got) flushed = 1;
    }
  }
  if (len) {
    le(f, len, 4);
    le(f, (unsigned long long)tu_pts, 8);
    fwrite(tu, 1, len, f);
  }
  fclose(f);
  return 0;
}
