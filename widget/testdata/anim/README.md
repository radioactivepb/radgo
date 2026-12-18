# widget/testdata/anim

Animated images for the animation tests (animimage_test.go). Both are
byte-for-byte copies of files in radlib-go's test data.

| File | From | Origin and licence |
|------|------|--------------------|
| `anim_ll.webp` | radlib-go `image/webp/testdata/anim_ll.webp` | libwebp-test-data (the WebM project's libwebp test images), BSD licence (libwebp's 3-clause BSD licence). |
| `a_RGBA_d2_b0.png` | radlib-go `image/apng/testdata/a_RGBA_d2_b0.png` | radlib-go's own APNG test data, under radlib-go's licence. |

Keep them unchanged: the tests check frame counts, sizes and pixels
against them. To update one, copy it again from radlib-go and say so here.
