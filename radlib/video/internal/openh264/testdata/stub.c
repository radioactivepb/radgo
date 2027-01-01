// A library with OpenH264's names that does what WHAT says, for the tests of
// what must not happen.
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

enum { NONE, OLD, CRASH, HANG, HUGE_PICTURE, WILD_STRIDE, WILD_PLANE, STATE, GREEDY };

struct info {
	int status;
	uint64_t in, out;
	int w, h, format, stride[2];
	unsigned char *dst[3];
};

static unsigned char pixels[1 << 16];

static long zero(void) { return 0; }

static int decode(void *self, const unsigned char *src, int n, unsigned char **dst, struct info *i) {
	*i = (struct info){1, i->in, i->in, 64, 64, 23, {64, 32}, {pixels, pixels + 4096, pixels + 5120}};
	switch (WHAT) {
	case CRASH:
		*(volatile int *)8 = 1;
	case HANG:
		for (;;)
			pause();
	case HUGE_PICTURE:
		i->w = i->h = 1 << 30;
		break;
	case WILD_STRIDE:
		i->stride[1] = -32;
		break;
	case WILD_PLANE:
		i->dst[1] = (unsigned char *)16;
		break;
	case STATE:
		return 0x2000;
	case GREEDY: // more memory than any video needs
		for (int n = 0; n < 32; n++) {
			void *p = malloc(64 << 20);
			if (!p)
				return 0x4000;
			memset(p, 1, 64 << 20);
		}
	}
	return 0;
}

static void *table[] = {zero, zero, zero, decode, zero, zero, zero, zero, zero, zero};
static void **object = table;

long WelsCreateDecoder(void **d) {
	if (WHAT == NONE)
		return 3;
	if (WHAT == OLD) // must not be asked for more than its version
		*(volatile int *)8 = 1;
	*d = &object;
	return 0;
}

void WelsGetCodecVersionEx(unsigned *v) {
	v[0] = 2;
	v[1] = WHAT == OLD ? 5 : 6;
	v[2] = v[3] = 0;
}
