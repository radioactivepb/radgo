# Regenerates the test images with ImageMagick, Pillow and exiftool 12.76.
# Run from this directory: python3 gen.py
import shutil, subprocess
from PIL import Image

ICC = "../../icc/testdata/sRGB-v2-micro.icc"
EXIF = ["-EXIF:Make=Canon", "-EXIF:Model=EOS R6", "-EXIF:LensModel=RF24-105mm F4 L IS USM",
        "-EXIF:DateTimeOriginal=2026:07:04 20:15:00", "-EXIF:SubSecTimeOriginal=25",
        "-EXIF:OffsetTimeOriginal=-05:00", "-EXIF:ExposureTime=0.004", "-EXIF:FNumber=5.6",
        "-EXIF:ISO=400", "-EXIF:FocalLength=50",
        "-EXIF:GPSLatitude=46.7867", "-EXIF:GPSLatitudeRef=N", "-EXIF:GPSLongitude=92.1005",
        "-EXIF:GPSLongitudeRef=W", "-EXIF:GPSAltitude=183.5", "-EXIF:GPSAltitudeRef=0",
        "-EXIF:Orientation#=6", "-EXIF:ImageDescription=EXIF description",
        "-EXIF:Artist=Exif Artist", "-EXIF:Copyright=Exif Copyright"]
XMP = ["-XMP-dc:Title=Lift bridge", "-XMP-dc:Description=XMP description",
       "-XMP-dc:Subject=bridge", "-XMP-dc:Subject=Duluth", "-XMP-dc:Creator=Jane Doe",
       "-XMP-dc:Rights=© 2026 Jane Doe", "-XMP-xmp:Rating=4"]
IPTC = ["-IPTC:ObjectName=IPTC title", "-IPTC:Keywords=iptc", "-IPTC:By-line=Iptc Byline",
        "-IPTC:CodedCharacterSet=UTF8"]

def tool(*args):
    subprocess.run(["exiftool", "-q", "-q", "-overwrite_original", *args], check=True)

subprocess.run(["convert", "-size", "16x8", "gradient:red-blue", "base.png"], check=True)
subprocess.run(["convert", "base.png", "-quality", "90", "full.jpg"], check=True)
shutil.copy("base.png", "full.png")
Image.open("base.png").convert("RGB").save("full.webp", lossless=True)
subprocess.run(["convert", "base.png", "-compress", "zip", "full.tif"], check=True)
subprocess.run(["convert", "base.png", "full.gif"], check=True)
for f in ["full.jpg", "full.png", "full.tif"]:
    tool(*EXIF, *XMP, *IPTC, "-ICC_Profile<=" + ICC, f)
tool(*EXIF, *XMP, "-ICC_Profile<=" + ICC, "full.webp")
tool("-XMP-dc:Title=Lift bridge", "-XMP-dc:Subject=bridge", "-XMP-xmp:Rating=4", "full.gif")
# XMP only, IPTC only: to check the merge order.
subprocess.run(["convert", "base.png", "-quality", "90", "iptc.jpg"], check=True)
tool(*IPTC, "iptc.jpg")
shutil.copy("../../avif/testdata/colors-animated-8bpc-alpha-exif-xmp.avif", "heif.avif")
import os; os.remove("base.png")
