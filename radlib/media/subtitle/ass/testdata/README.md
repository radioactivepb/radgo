# Test data

| File | What it is |
|------|------------|
| `sans.ttf`, `sans-bold.ttf` | DejaVu Sans 2.37 cut down to Latin, Hebrew and Arabic letters by `fonts.py` (fontTools). Bitstream Vera license plus public domain ([LICENSE-dejavu.txt](LICENSE-dejavu.txt)) |
| `libass.png` | the cases of `TestLibass` drawn by libass 0.17.1, in rows of 8 |
| `dump.c` | the program that draws them |

To make `libass.png` anew:

    cc -O2 -o /tmp/dump testdata/dump.c -lass
    RADGO_LIBASS=/tmp/dump go test -run TestLibass

`../../../matroska/testdata/styled.mkv` has `sans-bold.ttf` attached.
