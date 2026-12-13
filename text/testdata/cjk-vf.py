# Writes cjk-vf.ttc: a collection of two copies of radlib-go's
# font/sfnt/testdata/cff2-vf.otf (a CFF2 variable font made from scratch
# for tests: wght 100 to 900, default 100, mapping A, B and U+65E5), named
# "Noto Sans CJK JP" and "Noto Sans CJK KR", the way Fedora's
# NotoSansCJK-VF.ttc is laid out. Only the names change. Run from this
# directory with the radlib-go checkout beside radui-go:
#   python3 -I cjk-vf.py ../../../radlib-go/font/sfnt/testdata/cff2-vf.otf
import sys
from fontTools.ttLib import TTFont
from fontTools.ttLib.ttCollection import TTCollection

fonts = []
for region in ['JP', 'KR']:
    f = TTFont(sys.argv[1])
    family = 'Noto Sans CJK ' + region
    name = f['name']
    for rec in list(name.names):
        if rec.nameID in (1, 16):
            name.setName(family, rec.nameID, rec.platformID, rec.platEncID, rec.langID)
        elif rec.nameID in (4,):
            name.setName(family + ' Thin', rec.nameID, rec.platformID, rec.platEncID, rec.langID)
        elif rec.nameID == 6:
            name.setName('NotoSansCJK' + region + '-Thin', rec.nameID, rec.platformID, rec.platEncID, rec.langID)
    fonts.append(f)
c = TTCollection()
c.fonts = fonts
c.save('cjk-vf.ttc')
