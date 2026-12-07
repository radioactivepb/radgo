# Regenerates shape.json, the HarfBuzz reference for TestShapeOpenType:
#   python3 -m venv /tmp/hb && /tmp/hb/bin/pip install uharfbuzz
#   /tmp/hb/bin/python -I shape.py dejavu-shape.ttf > shape.json
# Each glyph is [glyph id, cluster (code point index), x advance,
# x offset, y offset] in font units, in visual order.
import sys, json, uharfbuzz as hb
path = sys.argv[1]
blob = hb.Blob.from_file_path(path)
face = hb.Face(blob); font = hb.Font(face)
out = {}
for s, d in [("office fluffy", "ltr"), ("سلام عليكم", "rtl"), ("لا", "rtl"), ("שָׁלוֹם", "rtl"), ("éậ", "ltr"), ("AVATAR Wo", "ltr")]:
    buf = hb.Buffer(); buf.add_str(s); buf.guess_segment_properties()
    buf.direction = d
    hb.shape(font, buf, {})
    out[s] = [[i.codepoint, i.cluster, p.x_advance, p.x_offset, p.y_offset] for i, p in zip(buf.glyph_infos, buf.glyph_positions)]
json.dump(out, sys.stdout, ensure_ascii=False, indent=0)
