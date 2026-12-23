#!/usr/bin/env python3
"""Puts labelled text screenshots into one picture for comparing rendering:
each at its real pixel size and again at 4x with nearest-neighbour scaling.

    python3 scripts/text-compare.py -o out.png "RadUI=a.png" "FreeType=b.png"

An argument without "=" is labelled with its file name. View the result at
100% zoom, or the viewer's own scaling blurs what is being compared.
Needs Pillow.
"""
import argparse
import os

from PIL import Image, ImageDraw, ImageFont

SCALE = 4
PAD = 8
BACKGROUND = (224, 224, 224)
INK = (0, 0, 0)


def labelled(arg):
    label, sep, path = arg.partition("=")
    if not sep or os.path.exists(arg):
        label, path = os.path.basename(arg), arg
    with Image.open(path) as im:
        rgba = im.convert("RGBA")
    # Transparent pixels show over white, as on a light window.
    white = Image.new("RGBA", rgba.size, (255, 255, 255, 255))
    return label, Image.alpha_composite(white, rgba).convert("RGB")


def compose(entries):
    font = ImageFont.load_default()
    rows = []  # (caption, image)
    for label, im in entries:
        big = im.resize((im.width * SCALE, im.height * SCALE), Image.Resampling.NEAREST)
        rows.append((label + " (1x)", im))
        rows.append(("%s (%dx)" % (label, SCALE), big))
    measure = ImageDraw.Draw(Image.new("RGB", (1, 1)))
    boxes = [measure.textbbox((0, 0), c, font=font) for c, _ in rows]
    line = max(b[3] for b in boxes) + 2
    width = 2 * PAD + max(max(im.width, b[2]) for (_, im), b in zip(rows, boxes))
    height = PAD + sum(line + im.height + PAD for _, im in rows)
    out = Image.new("RGB", (width, height), BACKGROUND)
    draw = ImageDraw.Draw(out)
    y = PAD
    for caption, im in rows:
        draw.text((PAD, y), caption, fill=INK, font=font)
        out.paste(im, (PAD, y + line))
        y += line + im.height + PAD
    return out


def main():
    ap = argparse.ArgumentParser(description=__doc__,
                                 formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("-o", "--output", required=True, help="PNG file to write")
    ap.add_argument("images", nargs="+", metavar="label=file.png")
    args = ap.parse_args()
    compose([labelled(a) for a in args.images]).save(args.output, "PNG")


if __name__ == "__main__":
    main()
