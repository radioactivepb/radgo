// dump draws a script with libass, for TestLibass:
//
//	cc -O2 -o dump dump.c -lass
//	dump script.ass fontdir font width height videowidth videoheight ms...
//
// It writes, for every time, the number of pictures, and of each its width,
// height, place, colour and type as 32-bit numbers, and then its pixels.
#include <ass/ass.h>
#include <stdio.h>
#include <stdlib.h>

static void quiet(int level, const char *f, va_list a, void *data) {}
static void put(int v) { fwrite(&v, 4, 1, stdout); }

int main(int n, char **arg) {
	if (n < 9) return 2;
	ASS_Library *l = ass_library_init();
	ass_set_message_cb(l, quiet, 0);
	ass_set_fonts_dir(l, arg[2]);
	ass_set_extract_fonts(l, 1);
	ASS_Renderer *r = ass_renderer_init(l);
	ass_set_frame_size(r, atoi(arg[4]), atoi(arg[5]));
	ass_set_storage_size(r, atoi(arg[6]), atoi(arg[7]));
	ass_set_fonts(r, NULL, arg[3], ASS_FONTPROVIDER_NONE, NULL, 0);
	ASS_Track *t = ass_read_file(l, arg[1], NULL);
	if (!t) return 1;
	for (int i = 8; i < n; i++) {
		int change, count = 0;
		ASS_Image *first = ass_render_frame(r, t, atoll(arg[i]), &change), *p;
		for (p = first; p; p = p->next) count++;
		put(count);
		for (p = first; p; p = p->next) {
			put(p->w), put(p->h), put(p->dst_x), put(p->dst_y), put((int)p->color), put(p->type);
			for (int y = 0; y < p->h; y++) fwrite(p->bitmap + y * p->stride, 1, p->w, stdout);
		}
	}
	return 0;
}
