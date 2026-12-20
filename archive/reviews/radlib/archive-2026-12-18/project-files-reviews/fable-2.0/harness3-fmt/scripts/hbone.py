import sys
sys.path.insert(0, '/root/work/fmt/py/site')
import uharfbuzz as hb
def shape(fp, text, script=None, direction=None, lang=None, feats=None, cl=0, flags=0, shapers=None):
    face = hb.Face(hb.Blob.from_file_path(fp)); font = hb.Font(face)
    buf = hb.Buffer(); buf.add_codepoints(text)
    if script: buf.script = script
    if direction: buf.direction = direction
    if lang: buf.language = lang
    buf.guess_segment_properties(); buf.cluster_level = hb.BufferClusterLevel(cl); buf.flags = hb.BufferFlags(flags)
    hb.shape(font, buf, feats or {})
    return [[i.codepoint, i.cluster, p.x_advance, p.y_advance, p.x_offset, p.y_offset] for i, p in zip(buf.glyph_infos, buf.glyph_positions)], buf.script
if __name__ == '__main__':
    fp = sys.argv[1]; sc = sys.argv[2] or None
    print(shape(fp, [int(x, 16) for x in sys.argv[3:]], sc))
