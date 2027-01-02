#!/usr/bin/env python3
"""Makes the files of this folder. Run it here. It needs ffmpeg, libsndfile,
and the programs dec722 and decg726, built from the C code that
internal/g72x translates: Steve Underwood's g722_decode.c, and Sun's g721.c,
g723_24.c and g723_40.c (decg726 takes the bits of a code and 1 for codes
filled from the top)."""
import ctypes, struct, subprocess, sys

def run(*args, data=None):
    return subprocess.run(args, input=data, check=True, capture_output=True).stdout

def chunks(b):
    at = 12
    while at + 8 <= len(b):
        n = struct.unpack("<I", b[at + 4:at + 8])[0]
        yield b[at:at + 4], b[at + 8:at + 8 + n]
        at += 8 + n + (n & 1)

def codes(path):
    return dict(chunks(open(path, "rb").read()))[b"data"]

tone = "aevalsrc=0.4*sin(2*PI*440*t)+0.3*sin(2*PI*1500*t*t)+0.2*random(0):d=0.25:s=%d"
for bits in (2, 3, 4, 5):
    name = "g726-%d.wav" % bits
    run("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", tone % 8000, "-c:a", "g726",
        "-code_size", str(bits), "-b:a", "%dk" % (8 * bits), "-fflags", "+bitexact", name)
    if bits > 2:  # Sun has no 16 kbit/s
        open("g726-%d.s16" % bits, "wb").write(run("decg726", str(bits), "1", data=codes(name)))

class Info(ctypes.Structure):
    _fields_ = [("frames", ctypes.c_int64), ("rate", ctypes.c_int), ("channels", ctypes.c_int),
                ("format", ctypes.c_int), ("sections", ctypes.c_int), ("seekable", ctypes.c_int)]

lib = ctypes.CDLL("libsndfile.so.1")
lib.sf_open.restype = ctypes.c_void_p
lib.sf_open.argtypes = [ctypes.c_char_p, ctypes.c_int, ctypes.POINTER(Info)]
lib.sf_write_short.argtypes = [ctypes.c_void_p, ctypes.c_void_p, ctypes.c_int64]
lib.sf_write_short.restype = ctypes.c_int64
lib.sf_close.argtypes = [ctypes.c_void_p]
pcm = run("ffmpeg", "-v", "error", "-f", "lavfi", "-i", tone % 8000, "-f", "s16le", "-")
info = Info(0, 8000, 1, 0x010000 | 0x30, 0, 0)  # WAVE, G.721
h = lib.sf_open(b"g721.wav", 0x20, ctypes.byref(info))
lib.sf_write_short(h, pcm, len(pcm) // 2)
lib.sf_close(h)
open("g721.s16", "wb").write(run("decg726", "4", "0", data=codes("g721.wav")))

run("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", tone % 16000, "-c:a", "g722",
    "-fflags", "+bitexact", "g722.wav")
open("g722.s16", "wb").write(run("dec722", data=codes("g722.wav")))

# AIFF-C with the same codes. FFmpeg reads it to the same samples.
def chunk(name, b):
    return name + struct.pack(">I", len(b)) + b + b"\0" * (len(b) & 1)

data = codes("g722.wav")
rate = bytes.fromhex("400cfa00000000000000")  # 16000 as 80 bits
a = (chunk(b"FVER", struct.pack(">I", 0xA2805140))
     + chunk(b"COMM", struct.pack(">hIh", 1, 2 * len(data), 16) + rate + b"G722\0\0")
     + chunk(b"SSND", b"\0" * 8 + data))
open("g722.aifc", "wb").write(b"FORM" + struct.pack(">I", 4 + len(a)) + b"AIFC" + a)
