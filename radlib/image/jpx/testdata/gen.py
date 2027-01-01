"""Writes cmyk.jp2 and lossy-ycc.jp2 from picture.png with Pillow (OpenJPEG).

pip install Pillow; python3 gen.py
"""
import os

from PIL import Image, ImageChops

here = os.path.dirname(os.path.abspath(__file__))
rgb = Image.open(os.path.join(here, "picture.png")).convert("RGB")
inks = [ImageChops.invert(c) for c in rgb.split()] + [Image.new("L", rgb.size, 0)]
Image.merge("CMYK", inks).save(os.path.join(here, "cmyk.jp2"))
rgb.convert("YCbCr").save(os.path.join(here, "lossy-ycc.jp2"))
