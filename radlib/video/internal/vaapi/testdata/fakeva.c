// A VA-API driver that only seems to decode: it knows the bitstream of each
// picture of the tests' clips by its hash, and copies the picture that ffmpeg
// made of it into the surface. It writes down what it is told, so that two
// programs can be compared, and checks what a real driver relies on and may not
// say. What is wrong goes to stderr as "fake: ...".
//
// The environment sets how it behaves:
//	LIBVA_FAKE_DATA      the file with the pictures, see fake_test.go
//	LIBVA_FAKE_LOG       the file to write all parameters to
//	LIBVA_FAKE_PROFILES  the profiles there are, such as ",7,17,"; all if not set
//	LIBVA_FAKE_MAX       the largest width and height, 4096 if not set
//	LIBVA_FAKE_DELAY     how many questions it takes until a surface is ready
//	LIBVA_FAKE_FAIL      every how many pictures one fails
//	LIBVA_FAKE_REFUSE    the picture from which on all are refused
//	LIBVA_FAKE_HANG      the picture that the card never ends, from 1
//	LIBVA_FAKE_CRASH     the picture at which the driver crashes
//	LIBVA_FAKE_ANY       unknown pictures are fine, and grey
//	LIBVA_FAKE_NOIMAGE   1: no vaGetImage, 2: no vaCreateImage either
//	LIBVA_FAKE_NOEXPORT  no vaExportSurfaceHandle
#define _GNU_SOURCE
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>
#include <va/va_backend.h>
#include <va/va_drmcommon.h>

#define wrong(...) (fprintf(stderr, "fake: " __VA_ARGS__), fputc('\n', stderr), fflush(stderr))
#define OK VA_STATUS_SUCCESS

enum { maxSurfaces = 512, maxThings = 8192 };

static int option(const char *name, int none) {
	const char *s = getenv(name);
	return s && *s ? atoi(s) : none;
}

// The pictures.
struct entry {
	uint64_t hash;
	uint32_t x, y, w, h;  // where it is in the coded picture
	uint32_t bits, field; // field: 0 for both
	uint32_t missing, _;  // there is no picture for it, so it is grey
	uint64_t offset;      // in the file
};
static struct { uint64_t n, size; struct entry *e; uint8_t *pictures; } data;
static FILE *logfile;
static int pictures; // decoded so far

struct surface {
	int used, fd;
	uint32_t w, h, pitch, size, chroma, fourcc;
	uint8_t *mem;
	int picture;  // the number of the last one, 0 for none
	int waiting;  // questions until it is ready
	int hangs, failed;
};
static struct surface surfaces[maxSurfaces];

struct thing { int used, type; uint32_t size, n; uint8_t *mem; int owned; int surface; VAImage image; int bound; };
static struct thing buffers[maxThings], images[64];
static struct { int used; VAProfile profile; uint32_t rt; } configs[16];
static struct { int used; VAConfigID config; int w, h; VASurfaceID target; int open; VABufferID bufs[maxThings]; int n; } contexts[16];

static struct surface *surf(VASurfaceID id) {
	if (id == 0 || id >= maxSurfaces || !surfaces[id].used) return 0;
	return &surfaces[id];
}

static int newBuffer(int type, uint32_t size, uint32_t n, const void *from) {
	for (int i = 1; i < maxThings; i++) {
		struct thing *b = &buffers[i];
		if (b->used) continue;
		*b = (struct thing){.used = 1, .type = type, .size = size, .n = n, .mem = calloc(n, size + 64), .owned = 1};
		if (from) memcpy(b->mem, from, (size_t)size * n);
		return i;
	}
	wrong("too many buffers");
	return 0;
}

static int hasProfile(VAProfile p) {
	switch (p) {
	case VAProfileH264ConstrainedBaseline: case VAProfileH264Main: case VAProfileH264High: case VAProfileH264High10:
	case VAProfileHEVCMain: case VAProfileHEVCMain10: case VAProfileVP9Profile0: case VAProfileVP9Profile2: case VAProfileAV1Profile0:
		break;
	default:
		return 0;
	}
	const char *s = getenv("LIBVA_FAKE_PROFILES");
	char name[16];
	snprintf(name, sizeof name, ",%d,", p);
	return !s || strstr(s, name);
}

static VAStatus Terminate(VADriverContextP c) {
	for (int i = 1; i < maxThings; i++) if (buffers[i].used) { wrong("a buffer is left"); break; }
	if (logfile) fclose(logfile);
	logfile = 0;
	return OK;
}

static VAStatus QueryConfigProfiles(VADriverContextP c, VAProfile *list, int *n) {
	*n = 0;
	for (int p = 0; p <= 36; p++) if (hasProfile(p)) list[(*n)++] = p;
	return OK;
}

static VAStatus QueryConfigEntrypoints(VADriverContextP c, VAProfile p, VAEntrypoint *list, int *n) {
	if (!hasProfile(p)) return VA_STATUS_ERROR_UNSUPPORTED_PROFILE;
	list[0] = VAEntrypointVLD;
	*n = 1;
	return OK;
}

static uint32_t rtFormats(VAProfile p) {
	switch (p) {
	case VAProfileH264High10: case VAProfileHEVCMain10: case VAProfileVP9Profile2: case VAProfileAV1Profile0: return VA_RT_FORMAT_YUV420 | VA_RT_FORMAT_YUV420_10;
	default: return VA_RT_FORMAT_YUV420;
	}
}

static VAStatus GetConfigAttributes(VADriverContextP c, VAProfile p, VAEntrypoint e, VAConfigAttrib *a, int n) {
	if (!hasProfile(p)) return VA_STATUS_ERROR_UNSUPPORTED_PROFILE;
	if (e != VAEntrypointVLD) return VA_STATUS_ERROR_UNSUPPORTED_ENTRYPOINT;
	for (int i = 0; i < n; i++) {
		switch (a[i].type) {
		case VAConfigAttribRTFormat: a[i].value = rtFormats(p); break;
		case VAConfigAttribMaxPictureWidth: case VAConfigAttribMaxPictureHeight: a[i].value = option("LIBVA_FAKE_MAX", 4096); break;
		default: a[i].value = VA_ATTRIB_NOT_SUPPORTED;
		}
	}
	return OK;
}

static VAStatus CreateConfig(VADriverContextP c, VAProfile p, VAEntrypoint e, VAConfigAttrib *a, int n, VAConfigID *id) {
	if (!hasProfile(p)) return VA_STATUS_ERROR_UNSUPPORTED_PROFILE;
	uint32_t rt = VA_RT_FORMAT_YUV420;
	for (int i = 0; i < n; i++) if (a[i].type == VAConfigAttribRTFormat) rt = a[i].value;
	if (!(rt & rtFormats(p))) return VA_STATUS_ERROR_UNSUPPORTED_RT_FORMAT;
	for (int i = 1; i < 16; i++) if (!configs[i].used) {
		configs[i].used = 1, configs[i].profile = p, configs[i].rt = rt;
		*id = i;
		return OK;
	}
	wrong("too many configurations");
	return VA_STATUS_ERROR_ALLOCATION_FAILED;
}

static VAStatus DestroyConfig(VADriverContextP c, VAConfigID id) {
	if (id == 0 || id >= 16 || !configs[id].used) { wrong("vaDestroyConfig(%#x)", id); return VA_STATUS_ERROR_INVALID_CONFIG; }
	configs[id].used = 0;
	return OK;
}

static VAStatus QueryConfigAttributes(VADriverContextP c, VAConfigID id, VAProfile *p, VAEntrypoint *e, VAConfigAttrib *a, int *n) {
	return VA_STATUS_ERROR_UNIMPLEMENTED;
}

static VAStatus QuerySurfaceAttributes(VADriverContextP c, VAConfigID id, VASurfaceAttrib *a, unsigned *n) {
	VASurfaceAttrib all[8];
	int k = 0;
	#define add(t, f, v) (all[k] = (VASurfaceAttrib){.type = t, .flags = f}, all[k].value.type = VAGenericValueTypeInteger, all[k++].value.value.i = v)
	if (id == 0 || id >= 16 || !configs[id].used) { wrong("vaQuerySurfaceAttributes of no configuration"); return VA_STATUS_ERROR_INVALID_CONFIG; }
	int both = VA_SURFACE_ATTRIB_GETTABLE | VA_SURFACE_ATTRIB_SETTABLE;
	if (configs[id].rt & VA_RT_FORMAT_YUV420) add(VASurfaceAttribPixelFormat, both, VA_FOURCC_NV12);
	if (configs[id].rt & VA_RT_FORMAT_YUV420_10) add(VASurfaceAttribPixelFormat, both, VA_FOURCC_P010);
	add(VASurfaceAttribMinWidth, VA_SURFACE_ATTRIB_GETTABLE, 1);
	add(VASurfaceAttribMinHeight, VA_SURFACE_ATTRIB_GETTABLE, 1);
	add(VASurfaceAttribMaxWidth, VA_SURFACE_ATTRIB_GETTABLE, option("LIBVA_FAKE_MAX", 4096));
	add(VASurfaceAttribMaxHeight, VA_SURFACE_ATTRIB_GETTABLE, option("LIBVA_FAKE_MAX", 4096));
	if (!a) { *n = k; return OK; }
	if (*n < k) { *n = k; return VA_STATUS_ERROR_MAX_NUM_EXCEEDED; }
	memcpy(a, all, k * sizeof *a);
	*n = k;
	return OK;
}

static VAStatus CreateSurfaces2(VADriverContextP c, unsigned format, unsigned w, unsigned h, VASurfaceID *ids, unsigned n, VASurfaceAttrib *a, unsigned na) {
	uint32_t fourcc = format == VA_RT_FORMAT_YUV420_10 ? VA_FOURCC_P010 : VA_FOURCC_NV12;
	for (unsigned i = 0; i < na; i++) if (a[i].type == VASurfaceAttribPixelFormat) {
		if (!(a[i].flags & VA_SURFACE_ATTRIB_SETTABLE) || a[i].value.type != VAGenericValueTypeInteger) wrong("a pixel format with the flags %#x", a[i].flags);
		if (a[i].value.value.i != fourcc) { wrong("the pixel format %#x for %#x", a[i].value.value.i, format); return VA_STATUS_ERROR_ATTR_NOT_SUPPORTED; }
	}
	for (unsigned k = 0; k < n; k++) {
		int i = 1;
		while (i < maxSurfaces && surfaces[i].used) i++;
		if (i == maxSurfaces) { wrong("too many surfaces"); return VA_STATUS_ERROR_ALLOCATION_FAILED; }
		struct surface *s = &surfaces[i];
		*s = (struct surface){.used = 1, .w = w, .h = h, .fourcc = fourcc, .fd = memfd_create("surface", MFD_CLOEXEC)};
		s->pitch = (w * (fourcc == VA_FOURCC_P010 ? 2 : 1) + 255) & ~255u;
		s->chroma = s->pitch * ((h + 31) & ~31u);
		s->size = s->chroma + s->pitch * ((h + 31) / 32 * 16);
		if (s->fd < 0 || ftruncate(s->fd, s->size) || (s->mem = mmap(0, s->size, PROT_READ | PROT_WRITE, MAP_SHARED, s->fd, 0)) == MAP_FAILED) {
			wrong("no memory for a surface");
			return VA_STATUS_ERROR_ALLOCATION_FAILED;
		}
		ids[k] = i;
	}
	return OK;
}

static VAStatus CreateSurfaces(VADriverContextP c, int w, int h, int format, int n, VASurfaceID *ids) { return CreateSurfaces2(c, format, w, h, ids, n, 0, 0); }

static VAStatus DestroySurfaces(VADriverContextP c, VASurfaceID *ids, int n) {
	for (int i = 0; i < n; i++) {
		struct surface *s = surf(ids[i]);
		if (!s) { wrong("vaDestroySurfaces(%#x)", ids[i]); return VA_STATUS_ERROR_INVALID_SURFACE; }
		if (s->waiting) wrong("a surface is destroyed while the card writes to it");
		munmap(s->mem, s->size);
		close(s->fd);
		s->used = 0;
	}
	return OK;
}

static VAStatus CreateContext(VADriverContextP c, VAConfigID config, int w, int h, int flag, VASurfaceID *targets, int n, VAContextID *id) {
	if (config == 0 || config >= 16 || !configs[config].used) { wrong("a context of no configuration"); return VA_STATUS_ERROR_INVALID_CONFIG; }
	for (int i = 0; i < n; i++) {
		struct surface *s = surf(targets[i]);
		if (!s || s->w < w || s->h < h) { wrong("surface %d of %d for the context is no good", i, n); return VA_STATUS_ERROR_INVALID_SURFACE; }
	}
	for (int i = 1; i < 16; i++) if (!contexts[i].used) {
		contexts[i].used = 1, contexts[i].config = config, contexts[i].w = w, contexts[i].h = h, contexts[i].open = 0;
		*id = i;
		return OK;
	}
	wrong("too many contexts");
	return VA_STATUS_ERROR_ALLOCATION_FAILED;
}

static VAStatus DestroyContext(VADriverContextP c, VAContextID id) {
	if (id == 0 || id >= 16 || !contexts[id].used) { wrong("vaDestroyContext(%#x)", id); return VA_STATUS_ERROR_INVALID_CONTEXT; }
	contexts[id].used = 0;
	return OK;
}

static VAStatus CreateBuffer(VADriverContextP c, VAContextID ctx, VABufferType type, unsigned size, unsigned n, void *from, VABufferID *id) {
	if (type != VAImageBufferType && (ctx == 0 || ctx >= 16 || !contexts[ctx].used)) { wrong("a buffer for no context"); return VA_STATUS_ERROR_INVALID_CONTEXT; }
	*id = newBuffer(type, size, n, from);
	return *id ? OK : VA_STATUS_ERROR_ALLOCATION_FAILED;
}

static struct thing *buffer(VABufferID id) { return id && id < maxThings && buffers[id].used ? &buffers[id] : 0; }

static VAStatus BufferSetNumElements(VADriverContextP c, VABufferID id, unsigned n) { return VA_STATUS_ERROR_UNIMPLEMENTED; }

static VAStatus MapBuffer(VADriverContextP c, VABufferID id, void **p) {
	struct thing *b = buffer(id);
	if (!b) { wrong("vaMapBuffer(%#x)", id); return VA_STATUS_ERROR_INVALID_BUFFER; }
	if (b->bound++) wrong("a buffer is mapped twice");
	*p = b->mem;
	return OK;
}

static VAStatus UnmapBuffer(VADriverContextP c, VABufferID id) {
	struct thing *b = buffer(id);
	if (!b || !b->bound) { wrong("vaUnmapBuffer(%#x)", id); return VA_STATUS_ERROR_INVALID_BUFFER; }
	b->bound = 0;
	return OK;
}

static VAStatus DestroyBuffer(VADriverContextP c, VABufferID id) {
	struct thing *b = buffer(id);
	if (!b) { wrong("vaDestroyBuffer(%#x)", id); return VA_STATUS_ERROR_INVALID_BUFFER; }
	if (b->owned) free(b->mem);
	b->used = 0;
	return OK;
}

static VAStatus BeginPicture(VADriverContextP c, VAContextID ctx, VASurfaceID target) {
	if (ctx == 0 || ctx >= 16 || !contexts[ctx].used || contexts[ctx].open) { wrong("vaBeginPicture out of turn"); return VA_STATUS_ERROR_INVALID_CONTEXT; }
	struct surface *s = surf(target);
	if (!s) { wrong("vaBeginPicture with the surface %#x", target); return VA_STATUS_ERROR_INVALID_SURFACE; }
	if (s->w < contexts[ctx].w || s->h < contexts[ctx].h) wrong("the surface is smaller than the context");
	contexts[ctx].open = 1, contexts[ctx].target = target, contexts[ctx].n = 0;
	return OK;
}

static VAStatus RenderPicture(VADriverContextP c, VAContextID ctx, VABufferID *ids, int n) {
	if (ctx == 0 || ctx >= 16 || !contexts[ctx].used || !contexts[ctx].open) { wrong("vaRenderPicture out of turn"); return VA_STATUS_ERROR_INVALID_CONTEXT; }
	for (int i = 0; i < n; i++) {
		if (!buffer(ids[i])) { wrong("vaRenderPicture with the buffer %#x", ids[i]); return VA_STATUS_ERROR_INVALID_BUFFER; }
		if (contexts[ctx].n < maxThings) contexts[ctx].bufs[contexts[ctx].n++] = ids[i];
	}
	return OK;
}

// What the log says. A surface is named by the picture in it. What has no meaning
// in a picture is left out: programs set it as they like.

static int printing;
#define say(...) (printing ? fprintf(logfile, __VA_ARGS__) : 0)
#define num(p, f) say(" %s=%lld", #f, (long long)(p)->f)
#define list(p, f, n) do { say(" %s=", #f); for (int i_ = 0; i_ < (n); i_++) say("%s%lld", i_ ? "," : "", (long long)(p)->f[i_]); } while (0)

static int current; // the surface
static int start;   // the order of the picture, from which the others are counted: ffmpeg's begin at some number

static const char *name(VASurfaceID id) {
	static char text[8][32];
	static int at;
	char *t = text[at++ % 8];
	struct surface *s = surf(id);
	if (id == VA_INVALID_ID) return "none";
	if (!s) { wrong("there is no surface %#x", id); return "?"; }
	if (id == current) return "itself";
	snprintf(t, 32, "#%d", s->picture);
	return t;
}

static int order(const void *a, const void *b) { return strcmp(a, b); }

static void h264Picture(char *to, const VAPictureH264 *p) {
	if (p->flags & VA_PICTURE_H264_INVALID || p->picture_id == VA_INVALID_ID) strcpy(to, "none");
	else snprintf(to, 96, "%s/%u/%#x/%d/%d", name(p->picture_id), p->frame_idx, p->flags, p->TopFieldOrderCnt - start, p->BottomFieldOrderCnt - start);
}

static void h264Param(const VAPictureParameterBufferH264 *p) {
	char t[16][96];
	start = p->CurrPic.flags & VA_PICTURE_H264_BOTTOM_FIELD ? p->CurrPic.BottomFieldOrderCnt : p->CurrPic.TopFieldOrderCnt;
	// Of the picture itself ffmpeg's flag for a reference comes too early, and it
	// may give the other field an order before that has one.
	VAPictureH264 it = p->CurrPic;
	it.flags &= ~(VA_PICTURE_H264_SHORT_TERM_REFERENCE | VA_PICTURE_H264_LONG_TERM_REFERENCE);
	if (it.flags & VA_PICTURE_H264_TOP_FIELD) it.BottomFieldOrderCnt = start;
	if (it.flags & VA_PICTURE_H264_BOTTOM_FIELD) it.TopFieldOrderCnt = start;
	h264Picture(t[0], &it);
	say(" CurrPic=%s refs:", t[0]);
	for (int i = 0; i < 16; i++) h264Picture(t[i], &p->ReferenceFrames[i]);
	qsort(t, 16, sizeof t[0], order);
	for (int i = 0; i < 16; i++) if (strcmp(t[i], "none")) say(" %s", t[i]);
	say("\n ");
	num(p, picture_width_in_mbs_minus1); num(p, picture_height_in_mbs_minus1); num(p, bit_depth_luma_minus8); num(p, bit_depth_chroma_minus8);
	num(p, num_ref_frames);
#define S(f) num(p, seq_fields.bits.f)
	S(chroma_format_idc); S(residual_colour_transform_flag); S(gaps_in_frame_num_value_allowed_flag); S(frame_mbs_only_flag); S(mb_adaptive_frame_field_flag);
	S(direct_8x8_inference_flag); S(MinLumaBiPredSize8x8); S(log2_max_frame_num_minus4); S(pic_order_cnt_type);
	if (p->seq_fields.bits.pic_order_cnt_type == 0) S(log2_max_pic_order_cnt_lsb_minus4);
	S(delta_pic_order_always_zero_flag);
	num(p, pic_init_qp_minus26); num(p, pic_init_qs_minus26); num(p, chroma_qp_index_offset); num(p, second_chroma_qp_index_offset);
#undef S
#define S(f) num(p, pic_fields.bits.f)
	S(entropy_coding_mode_flag); S(weighted_pred_flag); S(weighted_bipred_idc); S(transform_8x8_mode_flag); S(field_pic_flag); S(constrained_intra_pred_flag);
	S(pic_order_present_flag); S(deblocking_filter_control_present_flag); S(redundant_pic_cnt_present_flag); S(reference_pic_flag);
#undef S
	num(p, frame_num);
}

static void h264Slice(const VAPictureParameterBufferH264 *q, const VASliceParameterBufferH264 *p) {
	num(p, slice_data_bit_offset); num(p, first_mb_in_slice); num(p, slice_type); num(p, direct_spatial_mv_pred_flag);
	num(p, num_ref_idx_l0_active_minus1); num(p, num_ref_idx_l1_active_minus1); num(p, cabac_init_idc); num(p, slice_qp_delta);
	num(p, disable_deblocking_filter_idc); num(p, slice_alpha_c0_offset_div2); num(p, slice_beta_offset_div2);
	int n[2] = {p->slice_type == 2 || p->slice_type == 4 ? 0 : p->num_ref_idx_l0_active_minus1 + 1, p->slice_type == 1 ? p->num_ref_idx_l1_active_minus1 + 1 : 0};
	for (int l = 0; l < 2; l++) {
		const VAPictureH264 *list = l ? p->RefPicList1 : p->RefPicList0;
		say("\n  list%d:", l);
		for (int i = 0; i < 32; i++) {
			char t[96];
			h264Picture(t, &list[i]);
			if (i < n[l]) {
				say(" %s", t);
				int found = 0;
				for (int k = 0; k < 16; k++) found |= !(q->ReferenceFrames[k].flags & VA_PICTURE_H264_INVALID) && q->ReferenceFrames[k].picture_id == list[i].picture_id;
				if (!found) wrong("entry %d of list %d, %s, isn't among the reference frames", i, l, t);
			} else if (strcmp(t, "none")) wrong("entry %d of list %d, which has %d", i, l, n[l]);
		}
	}
	
	if (p->slice_type == 1 ? q->pic_fields.bits.weighted_bipred_idc == 1 : p->slice_type != 2 && q->pic_fields.bits.weighted_pred_flag) {
		num(p, luma_log2_weight_denom);
		if (q->seq_fields.bits.chroma_format_idc) num(p, chroma_log2_weight_denom);
	}
	num(p, luma_weight_l0_flag); num(p, luma_weight_l1_flag); num(p, chroma_weight_l0_flag); num(p, chroma_weight_l1_flag);
	if (p->luma_weight_l0_flag) { list(p, luma_weight_l0, n[0]); list(p, luma_offset_l0, n[0]); }
	if (p->luma_weight_l1_flag) { list(p, luma_weight_l1, n[1]); list(p, luma_offset_l1, n[1]); }
	if (p->chroma_weight_l0_flag) { list(p, chroma_weight_l0[0], 2 * n[0]); list(p, chroma_offset_l0[0], 2 * n[0]); }
	if (p->chroma_weight_l1_flag) { list(p, chroma_weight_l1[0], 2 * n[1]); list(p, chroma_offset_l1[0], 2 * n[1]); }
}

static void hevcParam(const VAPictureParameterBufferHEVC *p) {
	// That a picture is a field changes nothing in its decoding.
	const int fields = VA_PICTURE_HEVC_FIELD_PIC | VA_PICTURE_HEVC_BOTTOM_FIELD;
	say(" CurrPic=%s/%d/%#x refs:", name(p->CurrPic.picture_id), p->CurrPic.pic_order_cnt, p->CurrPic.flags & ~fields);
	char t[15][96];
	for (int i = 0; i < 15; i++) {
		const VAPictureHEVC *r = &p->ReferenceFrames[i];
		if (r->picture_id == VA_INVALID_ID || r->flags & VA_PICTURE_HEVC_INVALID) strcpy(t[i], "none");
		else snprintf(t[i], 96, "%s/%d/%#x", name(r->picture_id), r->pic_order_cnt, r->flags & ~fields);
	}
	qsort(t, 15, sizeof t[0], order);
	for (int i = 0; i < 15; i++) if (strcmp(t[i], "none")) say(" %s", t[i]);
	say("\n ");
	num(p, pic_width_in_luma_samples); num(p, pic_height_in_luma_samples);
#define S(f) num(p, pic_fields.bits.f)
	S(chroma_format_idc); S(separate_colour_plane_flag); S(pcm_enabled_flag); S(scaling_list_enabled_flag); S(transform_skip_enabled_flag); S(amp_enabled_flag);
	S(strong_intra_smoothing_enabled_flag); S(sign_data_hiding_enabled_flag); S(constrained_intra_pred_flag); S(cu_qp_delta_enabled_flag); S(weighted_pred_flag);
	S(weighted_bipred_flag); S(transquant_bypass_enabled_flag); S(tiles_enabled_flag); S(entropy_coding_sync_enabled_flag);
	S(pps_loop_filter_across_slices_enabled_flag); S(loop_filter_across_tiles_enabled_flag); S(pcm_loop_filter_disabled_flag); S(NoPicReorderingFlag); S(NoBiPredFlag);
#undef S
	num(p, sps_max_dec_pic_buffering_minus1); num(p, bit_depth_luma_minus8); num(p, bit_depth_chroma_minus8);
	num(p, log2_min_luma_coding_block_size_minus3);
	num(p, log2_diff_max_min_luma_coding_block_size); num(p, log2_min_transform_block_size_minus2); num(p, log2_diff_max_min_transform_block_size);
	if (p->pic_fields.bits.pcm_enabled_flag) {
		num(p, pcm_sample_bit_depth_luma_minus1); num(p, pcm_sample_bit_depth_chroma_minus1);
		num(p, log2_min_pcm_luma_coding_block_size_minus3); num(p, log2_diff_max_min_pcm_luma_coding_block_size);
	}
	num(p, max_transform_hierarchy_depth_intra); num(p, max_transform_hierarchy_depth_inter); num(p, init_qp_minus26); num(p, diff_cu_qp_delta_depth);
	num(p, pps_cb_qp_offset); num(p, pps_cr_qp_offset); num(p, log2_parallel_merge_level_minus2); num(p, num_tile_columns_minus1); num(p, num_tile_rows_minus1);
	if (p->pic_fields.bits.tiles_enabled_flag) { list(p, column_width_minus1, p->num_tile_columns_minus1); list(p, row_height_minus1, p->num_tile_rows_minus1); }
#define S(f) num(p, slice_parsing_fields.bits.f)
	S(lists_modification_present_flag); S(long_term_ref_pics_present_flag); S(sps_temporal_mvp_enabled_flag); S(cabac_init_present_flag); S(output_flag_present_flag);
	S(dependent_slice_segments_enabled_flag); S(pps_slice_chroma_qp_offsets_present_flag); S(sample_adaptive_offset_enabled_flag);
	S(deblocking_filter_override_enabled_flag); S(pps_disable_deblocking_filter_flag); S(slice_segment_header_extension_present_flag); S(RapPicFlag);
	S(IdrPicFlag); S(IntraPicFlag);
#undef S
	num(p, log2_max_pic_order_cnt_lsb_minus4); num(p, num_short_term_ref_pic_sets); num(p, num_long_term_ref_pic_sps);
	num(p, num_ref_idx_l0_default_active_minus1); num(p, num_ref_idx_l1_default_active_minus1); num(p, pps_beta_offset_div2); num(p, pps_tc_offset_div2);
	num(p, num_extra_slice_header_bits); num(p, st_rps_bits);
}

static void hevcSlice(const VAPictureParameterBufferHEVC *q, const VASliceParameterBufferHEVC *p) {
	num(p, slice_data_byte_offset); num(p, slice_segment_address);
#define S(f) num(p, LongSliceFlags.fields.f)
	S(LastSliceOfPic); S(dependent_slice_segment_flag); S(slice_type); S(color_plane_id); S(slice_sao_luma_flag); S(slice_sao_chroma_flag); S(mvd_l1_zero_flag);
	S(cabac_init_flag); S(slice_temporal_mvp_enabled_flag); S(slice_deblocking_filter_disabled_flag);
	S(slice_loop_filter_across_slices_enabled_flag);
	if (p->LongSliceFlags.fields.slice_type < 2 && p->LongSliceFlags.fields.slice_temporal_mvp_enabled_flag) { S(collocated_from_l0_flag); num(p, collocated_ref_idx); }
#undef S
	int type = p->LongSliceFlags.fields.slice_type;
	int n[2] = {type == 2 ? 0 : p->num_ref_idx_l0_active_minus1 + 1, type == 0 ? p->num_ref_idx_l1_active_minus1 + 1 : 0};
	for (int l = 0; l < 2; l++) {
		say("\n  list%d:", l);
		for (int i = 0; i < 15; i++) {
			int k = p->RefPicList[l][i];
			if (i >= n[l]) { if (k != 255) wrong("entry %d of list %d, which has %d", i, l, n[l]); continue; }
			if (k >= 15 || q->ReferenceFrames[k].flags & VA_PICTURE_HEVC_INVALID) { wrong("entry %d of list %d is %d", i, l, k); continue; }
			say(" %s/%d", name(q->ReferenceFrames[k].picture_id), q->ReferenceFrames[k].pic_order_cnt);
		}
	}
	num(p, num_ref_idx_l0_active_minus1); num(p, num_ref_idx_l1_active_minus1); num(p, slice_qp_delta); num(p, slice_cb_qp_offset);
	num(p, slice_cr_qp_offset); num(p, slice_beta_offset_div2); num(p, slice_tc_offset_div2);
	int w = type == 1 ? q->pic_fields.bits.weighted_pred_flag : type == 0 ? q->pic_fields.bits.weighted_bipred_flag : 0;
	if (w) {
		num(p, luma_log2_weight_denom); num(p, delta_chroma_log2_weight_denom);
		list(p, delta_luma_weight_l0, n[0]); list(p, luma_offset_l0, n[0]); list(p, delta_chroma_weight_l0[0], 2 * n[0]); list(p, ChromaOffsetL0[0], 2 * n[0]);
		list(p, delta_luma_weight_l1, n[1]); list(p, luma_offset_l1, n[1]); list(p, delta_chroma_weight_l1[0], 2 * n[1]); list(p, ChromaOffsetL1[0], 2 * n[1]);
	}
	num(p, five_minus_max_num_merge_cand); num(p, num_entry_point_offsets); num(p, entry_offset_to_subset_array); num(p, slice_data_num_emu_prevn_bytes);
}

static void vp9Param(const VADecPictureParameterBufferVP9 *p) {
	num(p, frame_width); num(p, frame_height); say(" refs:");
	for (int i = 0; i < 8; i++) say(" %s", name(p->reference_frames[i]));
	say("\n ");
#define S(f) num(p, pic_fields.bits.f)
	S(subsampling_x); S(subsampling_y); S(frame_type); S(show_frame); S(error_resilient_mode); S(intra_only); S(allow_high_precision_mv);
	S(frame_parallel_decoding_mode); S(reset_frame_context); S(refresh_frame_context); S(frame_context_idx); S(segmentation_enabled);
	S(segmentation_temporal_update); S(segmentation_update_map); S(lossless_flag);
	if (p->pic_fields.bits.frame_type && !p->pic_fields.bits.intra_only) {
		S(mcomp_filter_type); S(last_ref_frame); S(last_ref_frame_sign_bias); S(golden_ref_frame); S(golden_ref_frame_sign_bias); S(alt_ref_frame);
		S(alt_ref_frame_sign_bias);
	}
#undef S
	num(p, filter_level); num(p, sharpness_level); num(p, log2_tile_rows); num(p, log2_tile_columns); num(p, frame_header_length_in_bytes);
	num(p, first_partition_size);
	if (p->pic_fields.bits.segmentation_enabled) { list(p, mb_segment_tree_probs, 7); list(p, segment_pred_probs, 3); }
	num(p, profile); num(p, bit_depth);
}

static void vp9Slice(const VADecPictureParameterBufferVP9 *q, const VASliceParameterBufferVP9 *p) {
	for (int i = 0; i < (q->pic_fields.bits.segmentation_enabled ? 8 : 1); i++) {
		const VASegmentParameterVP9 *s = &p->seg_param[i];
		say("\n   segment %d:", i);
		num(s, segment_flags.fields.segment_reference_enabled); num(s, segment_flags.fields.segment_reference); num(s, segment_flags.fields.segment_reference_skipped);
		list(s, filter_level[0], 8);
		num(s, luma_ac_quant_scale); num(s, luma_dc_quant_scale); num(s, chroma_ac_quant_scale); num(s, chroma_dc_quant_scale);
	}
}

static void av1Param(const VADecPictureParameterBufferAV1 *p) {
	num(p, profile); num(p, order_hint_bits_minus_1); num(p, bit_depth_idx); num(p, matrix_coefficients);
#define S(f) num(p, seq_info_fields.fields.f)
	S(still_picture); S(use_128x128_superblock); S(enable_filter_intra); S(enable_intra_edge_filter); S(enable_interintra_compound); S(enable_masked_compound);
	S(enable_dual_filter); S(enable_order_hint); S(enable_jnt_comp); S(enable_cdef); S(mono_chrome); S(color_range); S(subsampling_x); S(subsampling_y);
	S(film_grain_params_present);
#undef S
	say("\n  current_frame=%s %s refs:", name(p->current_frame), p->current_display_picture == p->current_frame ? "shown" : "with grain");
	int inter = p->pic_info_fields.bits.frame_type == 1 || p->pic_info_fields.bits.frame_type == 3;
	for (int i = 0; inter && i < 8; i++) say(" %s", name(p->ref_frame_map[i]));
	num(p, anchor_frames_num); num(p, frame_width_minus1); num(p, frame_height_minus1);
	list(p, ref_frame_idx, 7); num(p, primary_ref_frame); num(p, order_hint);
#define S(f) num(p, seg_info.segment_info_fields.bits.f)
	S(enabled); S(update_map); S(temporal_update); S(update_data);
#undef S
	list(p, seg_info.feature_data[0], 64); list(p, seg_info.feature_mask, 8);
#define S(f) num(g, film_grain_info_fields.bits.f)
	const VAFilmGrainStructAV1 *g = &p->film_grain_info;
	S(apply_grain);
	if (g->film_grain_info_fields.bits.apply_grain) {
		S(chroma_scaling_from_luma); S(grain_scaling_minus_8); S(ar_coeff_lag); S(ar_coeff_shift_minus_6); S(grain_scale_shift); S(overlap_flag);
		S(clip_to_restricted_range);
		num(g, grain_seed); num(g, num_y_points); list(g, point_y_value, 14); list(g, point_y_scaling, 14);
		num(g, num_cb_points); list(g, point_cb_value, 10); list(g, point_cb_scaling, 10); num(g, num_cr_points); list(g, point_cr_value, 10);
		list(g, point_cr_scaling, 10); list(g, ar_coeffs_y, 24); list(g, ar_coeffs_cb, 25); list(g, ar_coeffs_cr, 25);
		num(g, cb_mult); num(g, cb_luma_mult); num(g, cb_offset); num(g, cr_mult); num(g, cr_luma_mult); num(g, cr_offset);
	}
#undef S
	say("\n ");
	num(p, tile_cols); num(p, tile_rows); list(p, width_in_sbs_minus_1, p->tile_cols); list(p, height_in_sbs_minus_1, p->tile_rows);
	num(p, tile_count_minus_1); num(p, context_update_tile_id);
#define S(f) num(p, pic_info_fields.bits.f)
	S(frame_type); S(show_frame); S(showable_frame);
	if (!p->seq_info_fields.fields.still_picture) S(error_resilient_mode); // ffmpeg forgets what follows for these
	 S(disable_cdf_update); S(allow_screen_content_tools);
	if (inter) S(force_integer_mv); // always 1 in the others, says the specification
	S(allow_intrabc); S(use_superres); S(allow_high_precision_mv); S(is_motion_mode_switchable); S(use_ref_frame_mvs); S(disable_frame_end_update_cdf);
	S(uniform_tile_spacing_flag); S(allow_warped_motion); S(large_scale_tile);
#undef S
	num(p, superres_scale_denominator); num(p, interp_filter); list(p, filter_level, 2); num(p, filter_level_u); num(p, filter_level_v);
	if (p->filter_level[0] || p->filter_level[1]) {
		num(p, loop_filter_info_fields.bits.sharpness_level); num(p, loop_filter_info_fields.bits.mode_ref_delta_enabled);
		num(p, loop_filter_info_fields.bits.mode_ref_delta_update); list(p, ref_deltas, 8); list(p, mode_deltas, 2);
	}
	num(p, base_qindex); num(p, y_dc_delta_q); num(p, u_dc_delta_q); num(p, u_ac_delta_q);
	num(p, v_dc_delta_q); num(p, v_ac_delta_q); num(p, qmatrix_fields.bits.using_qmatrix);
	if (p->qmatrix_fields.bits.using_qmatrix) { num(p, qmatrix_fields.bits.qm_y); num(p, qmatrix_fields.bits.qm_u); num(p, qmatrix_fields.bits.qm_v); }
#define S(f) num(p, mode_control_fields.bits.f)
	S(delta_q_present_flag); S(log2_delta_q_res); S(delta_lf_present_flag); S(log2_delta_lf_res); S(delta_lf_multi); S(tx_mode); S(reference_select);
	S(reduced_tx_set_used); S(skip_mode_present);
#undef S
	num(p, cdef_damping_minus_3); num(p, cdef_bits); list(p, cdef_y_strengths, 1 << (p->cdef_bits & 3)); list(p, cdef_uv_strengths, 1 << (p->cdef_bits & 3));
#define S(f) num(p, loop_restoration_fields.bits.f)
	S(yframe_restoration_type); S(cbframe_restoration_type); S(crframe_restoration_type); S(lr_unit_shift); S(lr_uv_shift);
#undef S
	for (int i = 0; i < 7; i++) { num(&p->wm[i], wmtype); list(&p->wm[i], wmmat, 6); num(&p->wm[i], invalid); }
}

static uint64_t hash(uint64_t h, const uint8_t *b, size_t n) {
	while (n--) h = (h ^ *b++) * 1099511628211u;
	return h;
}

// paint copies a picture to a surface, or makes it grey.
static void paint(struct surface *s, const struct entry *e) {
	int wide = s->fourcc == VA_FOURCC_P010 ? 2 : 1, step = e && e->field ? 2 : 1;
	if (!e || e->missing) {
		memset(s->mem, 0x80, s->size);
		return;
	}
	if (e->x + e->w > s->w || e->y + e->h > s->h) { wrong("a picture that is larger than its surface"); return; }
	if ((e->bits > 8) != (wide == 2)) { wrong("a picture of %u bits", e->bits); return; }
	const uint8_t *from = data.pictures + e->offset;
	for (uint32_t y = e->field ? e->field - 1 : 0; y < e->h; y += step)
		memcpy(s->mem + (e->y + y) * s->pitch + e->x * wide, from + (size_t)y * e->w * wide, e->w * wide);
	from += (size_t)e->w * e->h * wide;
	uint32_t row = (e->w + 1) / 2 * 2 * wide;
	for (uint32_t y = e->field ? e->field - 1 : 0; y < (e->h + 1) / 2; y += step)
		memcpy(s->mem + s->chroma + (e->y / 2 + y) * s->pitch + e->x / 2 * 2 * wide, from + (size_t)y * row, row);
}

static VAStatus EndPicture(VADriverContextP c, VAContextID ctx) {
	if (ctx == 0 || ctx >= 16 || !contexts[ctx].used || !contexts[ctx].open) { wrong("vaEndPicture out of turn"); return VA_STATUS_ERROR_INVALID_CONTEXT; }
	contexts[ctx].open = 0;
	pictures++;
	int refuse = option("LIBVA_FAKE_REFUSE", 0), fail = option("LIBVA_FAKE_FAIL", 0);
	if (pictures == option("LIBVA_FAKE_CRASH", 0)) abort();
	if (refuse && pictures >= refuse) return VA_STATUS_ERROR_DECODING_ERROR;
	VAProfile p = configs[contexts[ctx].config].profile;
	int h264 = p == VAProfileH264ConstrainedBaseline || p == VAProfileH264Main || p == VAProfileH264High || p == VAProfileH264High10;
	int hevc = p == VAProfileHEVCMain || p == VAProfileHEVCMain10, av1 = p == VAProfileAV1Profile0;
	size_t paramSize = h264 ? sizeof(VAPictureParameterBufferH264) : hevc ? sizeof(VAPictureParameterBufferHEVC) : av1 ? sizeof(VADecPictureParameterBufferAV1) : sizeof(VADecPictureParameterBufferVP9);
	size_t sliceSize = h264 ? sizeof(VASliceParameterBufferH264) : hevc ? sizeof(VASliceParameterBufferHEVC) : av1 ? sizeof(VASliceParameterBufferAV1) : sizeof(VASliceParameterBufferVP9);

	struct surface *s = surf(contexts[ctx].target), *shown = s;
	current = contexts[ctx].target;
	printing = logfile != 0;
	say("picture %d\n ", pictures);
	if (s->waiting && !s->picture) wrong("the card is still busy with the surface");
	const void *param = 0;
	struct thing *part = 0;
	uint64_t h = 14695981039346656037u;
	for (int i = 0; i < contexts[ctx].n; i++) {
		struct thing *b = buffer(contexts[ctx].bufs[i]);
		switch (b->type) {
		case VAPictureParameterBufferType:
			if (b->size != paramSize) { wrong("picture parameters of %u bytes, not %zu", b->size, paramSize); return VA_STATUS_ERROR_INVALID_PARAMETER; }
			param = b->mem;
			if (h264) h264Param(param);
			else if (hevc) hevcParam(param);
			else if (av1) av1Param(param);
			else vp9Param(param);
			say("\n");
			break;
		case VAIQMatrixBufferType:
			say("  scaling %016llx\n", (unsigned long long)hash(14695981039346656037u, b->mem, h264 ? 6 * 16 + 2 * 64 : 6 * 16 + 14 * 64 + 8));
			break;
		case VASliceParameterBufferType:
			if (b->size != sliceSize) { wrong("slice parameters of %u bytes, not %zu", b->size, sliceSize); return VA_STATUS_ERROR_INVALID_PARAMETER; }
			if (part) wrong("two slice parameters without data between them");
			part = b;
			break;
		case VASliceDataBufferType:
			if (!part || !param) { wrong("slice data without its parameters"); return VA_STATUS_ERROR_INVALID_PARAMETER; }
			for (uint32_t k = 0; k < part->n; k++) {
				const uint8_t *m = part->mem + k * sliceSize;
				const VASliceParameterBufferBase *q = (const void *)m;
				if ((uint64_t)q->slice_data_offset + q->slice_data_size > (uint64_t)b->size * b->n) { wrong("a slice beyond its data"); return VA_STATUS_ERROR_INVALID_PARAMETER; }
				if (q->slice_data_flag != VA_SLICE_DATA_FLAG_ALL) wrong("a part of a slice");
				h = hash(h, b->mem + q->slice_data_offset, q->slice_data_size);
				say("  slice of %u, %016llx:", q->slice_data_size, (unsigned long long)hash(14695981039346656037u, b->mem + q->slice_data_offset, q->slice_data_size));
				if (h264) h264Slice(param, (const void *)m);
				else if (hevc) hevcSlice(param, (const void *)m);
				else if (av1) { const VASliceParameterBufferAV1 *a = (const void *)m; num(a, tile_row); num(a, tile_column); num(a, anchor_frame_idx); num(a, tile_idx_in_tile_list); }
				else vp9Slice(param, (const void *)m);
				say("\n");
			}
			part = 0;
			break;
		default: wrong("a buffer of the type %d", b->type);
		}
	}
	if (!param) { wrong("a picture without parameters"); return VA_STATUS_ERROR_INVALID_PARAMETER; }
	if (av1) {
		const VADecPictureParameterBufferAV1 *a = param;
		if (a->current_frame != current) wrong("the picture goes to another surface than the target");
		if (a->current_display_picture != a->current_frame) shown = surf(a->current_display_picture);
		if (!shown) { wrong("there is no surface to show"); return VA_STATUS_ERROR_INVALID_SURFACE; }
		// Two pictures may have the same tiles.
		uint32_t more[2] = {a->order_hint | a->base_qindex << 8 | a->pic_info_fields.bits.frame_type << 16, a->film_grain_info.grain_seed};
		h = hash(h, (void *)more, sizeof more);
	}
	if (logfile) fflush(logfile);
	const struct entry *e = 0;
	// Small pictures of two clips may have the same bitstream.
	for (uint64_t i = 0; i < data.n && !e; i++) if (data.e[i].hash == h && (data.e[i].bits > 8) == (s->fourcc == VA_FOURCC_P010)) e = &data.e[i];
	if (data.n && !e && !option("LIBVA_FAKE_ANY", 0)) wrong("picture %d has a bitstream that isn't in the clips", pictures);
	if (shown != s) memset(s->mem, 0x55, s->size);
	paint(shown, e);
	struct surface *both[2] = {s, shown};
	for (int i = 0; i < 2; i++) {
		both[i]->picture = pictures;
		both[i]->waiting = option("LIBVA_FAKE_DELAY", 1);
		both[i]->hangs = pictures == option("LIBVA_FAKE_HANG", 0);
		both[i]->failed = fail && pictures % fail == 0;
	}
	return OK;
}

static VAStatus SyncSurface(VADriverContextP c, VASurfaceID id) {
	struct surface *s = surf(id);
	if (!s) { wrong("vaSyncSurface(%#x)", id); return VA_STATUS_ERROR_INVALID_SURFACE; }
	while (s->hangs) sleep(1);
	s->waiting = 0;
	return s->failed ? VA_STATUS_ERROR_DECODING_ERROR : OK;
}

static VAStatus QuerySurfaceStatus(VADriverContextP c, VASurfaceID id, VASurfaceStatus *status) {
	struct surface *s = surf(id);
	if (!s) { wrong("vaQuerySurfaceStatus(%#x)", id); return VA_STATUS_ERROR_INVALID_SURFACE; }
	*status = s->waiting || s->hangs ? VASurfaceRendering : VASurfaceReady;
	if (s->waiting) s->waiting--;
	return OK;
}

static VAStatus QueryImageFormats(VADriverContextP c, VAImageFormat *f, int *n) {
	f[0] = (VAImageFormat){.fourcc = VA_FOURCC_NV12, .byte_order = VA_LSB_FIRST, .bits_per_pixel = 12};
	f[1] = (VAImageFormat){.fourcc = VA_FOURCC_P010, .byte_order = VA_LSB_FIRST, .bits_per_pixel = 24};
	*n = 2;
	return OK;
}

static VAStatus newImage(const VAImageFormat *f, int w, int h, uint32_t pitch, uint32_t chroma, uint32_t size, uint8_t *mem, VAImage *out) {
	for (int i = 1; i < 64; i++) if (!images[i].used) {
		int b = newBuffer(VAImageBufferType, mem ? 1 : size, 1, 0);
		if (mem) { free(buffers[b].mem); buffers[b].mem = mem; buffers[b].owned = 0; }
		images[i].used = 1;
		images[i].image = (VAImage){
			.image_id = i, .format = *f, .buf = b, .width = w, .height = h, .data_size = size, .num_planes = 2, .pitches = {pitch, pitch}, .offsets = {0, chroma},
		};
		*out = images[i].image;
		return OK;
	}
	wrong("too many images");
	return VA_STATUS_ERROR_ALLOCATION_FAILED;
}

static VAStatus CreateImage(VADriverContextP c, VAImageFormat *f, int w, int h, VAImage *out) {
	if (option("LIBVA_FAKE_NOIMAGE", 0) > 1) return VA_STATUS_ERROR_UNIMPLEMENTED;
	if (f->fourcc != VA_FOURCC_NV12 && f->fourcc != VA_FOURCC_P010) return VA_STATUS_ERROR_INVALID_IMAGE_FORMAT;
	uint32_t pitch = (w * (f->fourcc == VA_FOURCC_P010 ? 2 : 1) + 63) & ~63u;
	return newImage(f, w, h, pitch, pitch * h, pitch * h + pitch * ((h + 1) / 2), 0, out);
}

static VAStatus DeriveImage(VADriverContextP c, VASurfaceID id, VAImage *out) {
	struct surface *s = surf(id);
	if (!s) { wrong("vaDeriveImage(%#x)", id); return VA_STATUS_ERROR_INVALID_SURFACE; }
	if (s->waiting) wrong("the surface isn't ready");
	VAImageFormat f = {.fourcc = s->fourcc, .byte_order = VA_LSB_FIRST};
	return newImage(&f, s->w, s->h, s->pitch, s->chroma, s->size, s->mem, out);
}

static VAStatus DestroyImage(VADriverContextP c, VAImageID id) {
	if (id == 0 || id >= 64 || !images[id].used) { wrong("vaDestroyImage(%#x)", id); return VA_STATUS_ERROR_INVALID_IMAGE; }
	images[id].used = 0;
	return DestroyBuffer(c, images[id].image.buf);
}

static VAStatus GetImage(VADriverContextP c, VASurfaceID id, int x, int y, unsigned w, unsigned h, VAImageID image) {
	if (option("LIBVA_FAKE_NOIMAGE", 0)) return VA_STATUS_ERROR_OPERATION_FAILED;
	struct surface *s = surf(id);
	if (!s || image == 0 || image >= 64 || !images[image].used) { wrong("vaGetImage(%#x, %#x)", id, image); return VA_STATUS_ERROR_INVALID_SURFACE; }
	VAImage *v = &images[image].image;
	if (s->waiting) wrong("the surface isn't ready");
	if (x || y || w > s->w || h > s->h || w > v->width || h > v->height || v->format.fourcc != s->fourcc) { wrong("vaGetImage of %u x %u", w, h); return VA_STATUS_ERROR_INVALID_PARAMETER; }
	uint8_t *to = buffers[v->buf].mem;
	uint32_t row = w * (s->fourcc == VA_FOURCC_P010 ? 2 : 1);
	for (unsigned i = 0; i < h; i++) memcpy(to + i * v->pitches[0], s->mem + i * s->pitch, row);
	for (unsigned i = 0; i < (h + 1) / 2; i++) memcpy(to + v->offsets[1] + i * v->pitches[1], s->mem + s->chroma + i * s->pitch, row);
	return OK;
}

static VAStatus ExportSurfaceHandle(VADriverContextP c, VASurfaceID id, uint32_t type, uint32_t flags, void *to) {
	if (option("LIBVA_FAKE_NOEXPORT", 0)) return VA_STATUS_ERROR_UNIMPLEMENTED;
	struct surface *s = surf(id);
	if (!s || type != VA_SURFACE_ATTRIB_MEM_TYPE_DRM_PRIME_2 || flags != (VA_EXPORT_SURFACE_READ_ONLY | VA_EXPORT_SURFACE_SEPARATE_LAYERS)) {
		wrong("vaExportSurfaceHandle(%#x, %#x, %#x)", id, type, flags);
		return VA_STATUS_ERROR_INVALID_PARAMETER;
	}
	int ten = s->fourcc == VA_FOURCC_P010;
	VADRMPRIMESurfaceDescriptor *d = to;
	d->fourcc = s->fourcc, d->width = s->w, d->height = s->h, d->num_objects = 1, d->num_layers = 2;
	d->objects[0].fd = fcntl(s->fd, F_DUPFD_CLOEXEC, 0), d->objects[0].size = s->size, d->objects[0].drm_format_modifier = 0;
	for (int i = 0; i < 2; i++) {
		d->layers[i].drm_format = i ? (ten ? VA_FOURCC('G', 'R', '3', '2') : VA_FOURCC('G', 'R', '8', '8')) : ten ? VA_FOURCC('R', '1', '6', ' ') : VA_FOURCC('R', '8', ' ', ' ');
		d->layers[i].num_planes = 1, d->layers[i].object_index[0] = 0, d->layers[i].offset[0] = i ? s->chroma : 0, d->layers[i].pitch[0] = s->pitch;
	}
	return OK;
}

static VAStatus none() { return VA_STATUS_ERROR_UNIMPLEMENTED; }

#define JOIN(a, b) __vaDriverInit_##a##_##b
#define INIT(a, b) JOIN(a, b)
VAStatus INIT(VA_MAJOR_VERSION, VA_MINOR_VERSION)(VADriverContextP c) {
	const char *path = getenv("LIBVA_FAKE_DATA");
	int fd = path ? open(path, O_RDONLY | O_CLOEXEC) : -1;
	if (fd >= 0) {
		off_t size = lseek(fd, 0, SEEK_END);
		uint64_t *m = mmap(0, size, PROT_READ, MAP_PRIVATE, fd, 0);
		close(fd);
		if (m == MAP_FAILED) return VA_STATUS_ERROR_ALLOCATION_FAILED;
		data.n = m[0], data.size = m[1], data.e = (void *)(m + 2), data.pictures = (void *)(data.e + data.n);
	}
	path = getenv("LIBVA_FAKE_LOG");
	if (path) logfile = fopen(path, "a");
	c->version_major = VA_MAJOR_VERSION, c->version_minor = VA_MINOR_VERSION;
	c->max_profiles = 40, c->max_entrypoints = 4, c->max_attributes = 32, c->max_image_formats = 4, c->max_subpic_formats = 1, c->max_display_attributes = 1;
	c->str_vendor = "Mesa Gallium driver 0.0 for Fake Card (radgo, tests)";
	struct VADriverVTable *v = c->vtable;
	void **all = (void **)v;
	for (size_t i = 0; i < offsetof(struct VADriverVTable, vaCreateMFContext) / sizeof *all; i++) all[i] = none;
	#define set(f) v->va##f = f
	set(Terminate); set(QueryConfigProfiles); set(QueryConfigEntrypoints); set(GetConfigAttributes); set(CreateConfig); set(DestroyConfig);
	set(QueryConfigAttributes); set(QuerySurfaceAttributes); set(CreateSurfaces); set(CreateSurfaces2); set(DestroySurfaces); set(CreateContext); set(DestroyContext);
	set(CreateBuffer); set(BufferSetNumElements); set(MapBuffer); set(UnmapBuffer); set(DestroyBuffer); set(BeginPicture); set(RenderPicture); set(EndPicture);
	set(SyncSurface); set(QuerySurfaceStatus); set(QueryImageFormats); set(CreateImage); set(DeriveImage); set(DestroyImage); set(GetImage); set(ExportSurfaceHandle);
	return OK;
}
