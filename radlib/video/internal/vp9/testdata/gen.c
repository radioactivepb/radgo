// gen makes the clips that ffmpeg's command line cannot, through libvpx's
// public API. It is not part of the tests; to remake a clip:
//
//	gcc -O2 gen.c -lvpx -o gen && ./gen svc svc.ivf
//
// Modes: resize (inter frames that scale their references), roi (segmentation
// with every feature), svc (three spatial layers in superframes) and intraonly
// (spatial layers whose base layer restarts with an intra-only frame).
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <vpx/vp8cx.h>
#include <vpx/vpx_encoder.h>

#define W 320
#define H 240

static void die(const char *what, vpx_codec_ctx_t *c) {
  fprintf(stderr, "%s: %s %s\n", what, vpx_codec_error(c),
          vpx_codec_error_detail(c) ? vpx_codec_error_detail(c) : "");
  exit(1);
}

static void le(FILE *f, unsigned long long v, int n) {
  for (int i = 0; i < n; i++) fputc((int)(v >> (8 * i)) & 255, f);
}

static void fill(vpx_image_t *img, int n) {
  for (int p = 0; p < 3; p++) {
    int w = p ? (img->d_w + 1) / 2 : img->d_w;
    int h = p ? (img->d_h + 1) / 2 : img->d_h;
    for (int y = 0; y < h; y++)
      for (int x = 0; x < w; x++)
        img->planes[p][y * img->stride[p] + x] =
            (unsigned char)(((x + n * 3) / 32 + y / 32) % 2 ? 60 + p * 50 : 180 - p * 40);
  }
}

int main(int argc, char **argv) {
  if (argc != 3) return 2;
  const char *mode = argv[1];
  int svc = !strcmp(mode, "svc") || !strcmp(mode, "intraonly");
  int frames = !strcmp(mode, "resize") ? 18 : !strcmp(mode, "svc") ? 4 : 6;

  vpx_codec_enc_cfg_t cfg;
  vpx_codec_ctx_t c;
  if (vpx_codec_enc_config_default(vpx_codec_vp9_cx(), &cfg, 0)) return 1;
  cfg.g_w = W;
  cfg.g_h = H;
  cfg.g_timebase.num = 1;
  cfg.g_timebase.den = 30;
  cfg.g_lag_in_frames = 0;
  cfg.rc_end_usage = VPX_CBR;
  cfg.rc_target_bitrate = 60;
  cfg.g_error_resilient = 0;
  cfg.kf_max_dist = 1000;
  cfg.g_threads = 1;

  if (svc) {
    cfg.ss_number_layers = 3;
    cfg.ts_number_layers = 1;
    cfg.ts_rate_decimator[0] = 1;
    cfg.ss_target_bitrate[0] = 10;
    cfg.ss_target_bitrate[1] = 20;
    cfg.ss_target_bitrate[2] = 30;
    for (int i = 0; i < 3; i++) cfg.layer_target_bitrate[i] = cfg.ss_target_bitrate[i];
    cfg.temporal_layering_mode = VP9E_TEMPORAL_LAYERING_MODE_NOLAYERING;
    cfg.g_error_resilient = 0;
  }
  if (vpx_codec_enc_init(&c, vpx_codec_vp9_cx(), &cfg, 0)) die("init", &c);
  if (vpx_codec_control(&c, VP8E_SET_CPUUSED, 7)) die("cpuused", &c);
  if (svc) {
    vpx_svc_extra_cfg_t x;
    memset(&x, 0, sizeof(x));
    for (int i = 0; i < 3; i++) {
      x.scaling_factor_num[i] = 1 << i;
      x.scaling_factor_den[i] = 4;
      x.max_quantizers[i] = 52;
      x.min_quantizers[i] = 2;
    }
    if (vpx_codec_control(&c, VP9E_SET_SVC, 1)) die("svc", &c);
    if (vpx_codec_control(&c, VP9E_SET_SVC_PARAMETERS, &x)) die("svc params", &c);
  }

  unsigned char map[(H / 8) * (W / 8)];
  if (!strcmp(mode, "roi")) {
    // Without cyclic refresh, which would take the segments for itself.
    if (vpx_codec_control(&c, VP9E_SET_AQ_MODE, 0)) die("aq", &c);
    vpx_roi_map_t roi;
    memset(&roi, 0, sizeof(roi));
    roi.enabled = 1;
    roi.rows = H / 8;
    roi.cols = W / 8;
    roi.roi_map = map;
    for (int y = 0; y < H / 8; y++)
      for (int x = 0; x < W / 8; x++) map[y * (W / 8) + x] = (x / 5 + y / 5) & 7;
    int dq[8] = {0, -20, 20, -5, 5, 0, 0, 40};
    int dlf[8] = {0, 10, -10, 0, 0, 3, 0, -3};
    for (int i = 0; i < 8; i++) {
      roi.delta_q[i] = dq[i];
      roi.delta_lf[i] = dlf[i];
      roi.ref_frame[i] = -1;
    }
    roi.skip[5] = 1;
    roi.ref_frame[6] = 1;
    if (vpx_codec_control(&c, VP9E_SET_ROI_MAP, &roi)) die("roi", &c);
  }

  vpx_image_t img;
  if (!vpx_img_alloc(&img, VPX_IMG_FMT_I420, W, H, 16)) return 1;
  FILE *f = fopen(argv[2], "wb");
  if (!f) return 1;
  fwrite("DKIF", 1, 4, f);
  le(f, 0, 2);
  le(f, 32, 2);
  fwrite("VP90", 1, 4, f);
  le(f, W, 2);
  le(f, H, 2);
  le(f, 30, 4);
  le(f, 1, 4);
  le(f, 0, 8);

  int w = W, h = H;
  for (int n = 0; n <= frames; n++) {
    if (!strcmp(mode, "resize")) {
      static const int sizes[][2] = {{320, 240}, {240, 180}, {180, 136}, {272, 200}, {320, 240}, {200, 150}};
      if (n < frames && n / 3 < 6 && (sizes[n / 3][0] != w || sizes[n / 3][1] != h)) {
        w = sizes[n / 3][0];
        h = sizes[n / 3][1];
        cfg.g_w = w;
        cfg.g_h = h;
        if (vpx_codec_enc_config_set(&c, &cfg)) die("resize", &c);
        vpx_img_free(&img);
        if (!vpx_img_alloc(&img, VPX_IMG_FMT_I420, w, h, 16)) return 1;
      }
    }
    if (!strcmp(mode, "intraonly") && (n == 2 || n == 4)) {
      vpx_svc_spatial_layer_sync_t sync;
      memset(&sync, 0, sizeof(sync));
      sync.spatial_layer_sync[0] = 1;
      sync.base_layer_intra_only = 1;
      if (vpx_codec_control(&c, VP9E_SET_SVC_SPATIAL_LAYER_SYNC, &sync)) die("sync", &c);
    }
    fill(&img, n);
    if (vpx_codec_encode(&c, n < frames ? &img : NULL, n, 1, 0, VPX_DL_REALTIME)) die("encode", &c);
    vpx_codec_iter_t it = NULL;
    const vpx_codec_cx_pkt_t *pkt;
    while ((pkt = vpx_codec_get_cx_data(&c, &it))) {
      if (pkt->kind != VPX_CODEC_CX_FRAME_PKT) continue;
      le(f, pkt->data.frame.sz, 4);
      le(f, (unsigned long long)pkt->data.frame.pts, 8);
      fwrite(pkt->data.frame.buf, 1, pkt->data.frame.sz, f);
    }
  }
  fclose(f);
  return 0;
}
