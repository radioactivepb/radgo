// Decodes with libtheora, the format's own library, for TestReference:
//	cc -o reference reference.c -ltheoradec -logg
// It reads packets, each after its length in 4 bytes (little endian), and
// writes the samples of the part of each frame that is to be seen.
#include <stdio.h>
#include <stdlib.h>
#include <theora/theoradec.h>

int main(void) {
	th_info info;
	th_comment comment;
	th_setup_info *setup = NULL;
	th_dec_ctx *decoder = NULL;
	unsigned char n[4];
	long number = 0;

	th_info_init(&info);
	th_comment_init(&comment);
	while (fread(n, 1, 4, stdin) == 4) {
		ogg_packet p = {0};
		p.bytes = n[0] | n[1] << 8 | n[2] << 16 | (long)n[3] << 24;
		p.packet = malloc(p.bytes + 1);
		p.b_o_s = number == 0;
		p.packetno = number++;
		if (fread(p.packet, 1, p.bytes, stdin) != p.bytes) return 1;
		if (number <= 3) {
			if (th_decode_headerin(&info, &comment, &setup, &p) <= 0) return 2;
			if (number == 3 && !(decoder = th_decode_alloc(&info, setup))) return 3;
			free(p.packet);
			continue;
		}
		ogg_int64_t granule;
		int r = th_decode_packetin(decoder, &p, &granule);
		if (r != 0 && r != TH_DUPFRAME) return 4;
		free(p.packet);
		th_ycbcr_buffer planes;
		th_decode_ycbcr_out(decoder, planes);
		for (int i = 0; i < 3; i++) {
			int x = info.pic_x, y = info.pic_y, w = info.pic_width, h = info.pic_height;
			if (i > 0 && info.pixel_fmt != TH_PF_444) x /= 2, w = (w + 1) / 2;
			if (i > 0 && info.pixel_fmt == TH_PF_420) y /= 2, h = (h + 1) / 2;
			for (int row = y; row < y + h; row++)
				fwrite(planes[i].data + (long)row * planes[i].stride + x, 1, w, stdout);
		}
	}
	return 0;
}
