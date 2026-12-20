import glob, os, json, random
from PIL import Image, ImageCms
random.seed(7)
import sys
profiles, out = sys.argv[1], sys.argv[2]  # usage: pillowvec.py <profile dir> <out dir>
srgb = ImageCms.createProfile("sRGB")
files = sorted(glob.glob(os.path.join(profiles, '**', '*.ic[cm]'), recursive=True))
index = []
N = 30000
modes = {"RGB ": ("RGB", 3), "CMYK": ("CMYK", 4), "GRAY": ("L", 1), "Lab ": ("LAB", 3)}
for f in files:
    try:
        p = ImageCms.getOpenProfile(f)
    except Exception:
        continue
    try:
        cs = p.profile.xcolor_space
    except Exception:
        continue
    if cs not in modes:
        continue
    mode, n = modes[cs]
    data = bytes(random.randrange(256) for _ in range(n * N))
    im = Image.frombytes(mode, (N, 1), data)
    base = os.path.basename(f) + "_" + str(len(index))
    open(os.path.join(out, base + ".in"), "wb").write(data)
    for intent in range(4):
        for flags, tag in ((0, "opt"), (0x100, "noopt")):
            try:
                t = ImageCms.buildTransform(p, srgb, mode, "RGB", intent, flags)
                res = t.apply(im).tobytes()
            except Exception as e:
                continue
            name = f"{base}.{intent}.{tag}"
            open(os.path.join(out, name), "wb").write(res)
            index.append({"profile": f, "in": base + ".in", "out": name, "intent": intent, "flags": tag, "mode": mode})
json.dump(index, open(os.path.join(out, "index.json"), "w"), indent=0)
print(len(index))
