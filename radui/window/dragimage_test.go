package window

import "testing"

func TestDragImage(t *testing.T) {
	one := []byte{1}
	for _, c := range []struct {
		name string
		data map[string][]byte
		want string
	}{
		{"none", map[string][]byte{"text/plain": one}, ""},
		{"PNG first", map[string][]byte{"image/jpeg": one, "Image/PNG; x=y": one}, "Image/PNG; x=y"},
		{"by name", map[string][]byte{"image/tiff": one, "image/jpeg": one, "text/plain": one}, "image/jpeg"},
		{"empty", map[string][]byte{"image/png": nil, "image/tiff": one}, "image/tiff"},
	} {
		if got := dragImage(c.data); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDragPictureSize(t *testing.T) {
	for _, c := range [][4]float64{{32, 32, 32, 32}, {1600, 800, 160, 80}, {10, 320, 5, 160}, {5000, 1, 160, 1}} {
		if w, h := dragPictureSize(c[0], c[1]); w != c[2] || h != c[3] {
			t.Errorf("%v by %v: %v by %v, want %v by %v", c[0], c[1], w, h, c[2], c[3])
		}
	}
}
