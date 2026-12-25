package text

import (
	"cmp"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// PingFang is macOS's font for Chinese, but since macOS 15 the copy it
// draws with lies in a private framework and has outlines only in Apple's
// own hvgl table, which font/sfnt does not read. Some Macs also keep a
// PingFang.ttc with ordinary outlines among the fonts they have
// downloaded (#315). That one file is looked for there, and nothing else
// of the folder, and as a fallback it draws only the characters of cjkText,
// so that no other choice of font changes.
//
// Nor is it to move a line: the file asks for 1.06 em above the baseline
// and 0.34 below, far more than its ideographs take and than the other
// fonts for them ask for, so behind other fonts it gets lineMetrics. As
// the first font of a Face it keeps its own.

// pingFangAscent and pingFangDescent are what the downloaded PingFang asks
// of a line as a fallback, in ems: the box of its ideographs, with room for
// those and the full-width brackets that reach past the usual 0.88 and
// 0.12. Both are inside the line of San Francisco (0.97 and 0.21) and of
// Helvetica Neue (0.95 and 0.21), so Chinese in their text leaves the line
// as it is.
const (
	pingFangAscent  = 0.90
	pingFangDescent = 0.20
)

// lineMetrics returns what a line of f has to hold of fo, a font that drew
// some of it: fo's metrics, but no more than the box of its ideographs for
// the downloaded PingFang behind another font.
func (f *Face) lineMetrics(fo *Font) Metrics {
	m := f.fontMetrics(fo)
	if fo.pingFang && fo != f.Fonts[0] {
		m.Ascent = min(m.Ascent, pingFangAscent*f.Size)
		m.Descent = min(m.Descent, pingFangDescent*f.Size)
	}
	return m
}

// macAssetsDir is where macOS keeps what it downloads, "" on other
// systems. A variable for tests.
var macAssetsDir = assetsDir(runtime.GOOS)

func assetsDir(goos string) string {
	if goos == "darwin" {
		return "/System/Library/AssetsV2"
	}
	return ""
}

// pingFangFamilies are the families of PingFang.ttc that are taken.
var pingFangFamilies = []string{"PingFang SC", "PingFang TC", "PingFang HK", "PingFang MO"}

// maxAssetEntries bounds the directory entries read to find PingFang.ttc,
// in all folders together. A variable for tests.
var maxAssetEntries = 20_000

// pingFangFiles returns the files under root that match
// com_apple_MobileAsset_Font*/*.asset/AssetData/PingFang.ttc, those of the
// highest numbered folder first.
func pingFangFiles(root string) []string {
	left := maxAssetEntries
	names := func(dir string) []string {
		d, err := os.Open(dir)
		if err != nil {
			return nil
		}
		defer d.Close()
		var out []string
		for left > 0 {
			batch, err := d.Readdirnames(min(left, 1024))
			out = append(out, batch...)
			left -= len(batch)
			if err != nil {
				break
			}
		}
		slices.Sort(out)
		return out
	}
	const prefix = "com_apple_MobileAsset_Font"
	number := func(folder string) int {
		n, _ := strconv.Atoi(strings.TrimPrefix(folder, prefix))
		return n
	}
	folders := slices.DeleteFunc(names(root), func(name string) bool { return !strings.HasPrefix(name, prefix) })
	slices.SortStableFunc(folders, func(a, b string) int { return cmp.Compare(number(b), number(a)) })
	var out []string
	for _, folder := range folders {
		dir := filepath.Join(root, folder)
		for _, asset := range names(dir) {
			if !strings.HasSuffix(asset, ".asset") {
				continue
			}
			p := filepath.Join(dir, asset, "AssetData", "PingFang.ttc")
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
				out = append(out, p)
			}
		}
	}
	return out
}

// pingFangFaces returns the faces of the file at path that are of
// pingFangFamilies, reading only their names and styles.
func pingFangFaces(path string) []sysfont.Font {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []sysfont.Font
	for i, n := 0, 1; i < n && i < 256; i++ {
		info, count, err := sfnt.ReadInfo(f, i)
		if i == 0 {
			n = count
		}
		if err == nil && madeFor(info.Family, pingFangFamilies) {
			out = append(out, sysfont.Font{Path: path, Index: i, Info: info})
		}
	}
	return out
}

// cjkText reports whether r is of Chinese or Japanese text: Han
// characters, bopomofo and kana, and the punctuation and full-width forms
// written with them.
func cjkText(r rune) bool {
	return r >= 0x2E80 && (unicode.In(r, unicode.Han, unicode.Bopomofo, unicode.Hiragana, unicode.Katakana) ||
		r >= 0x3000 && r <= 0x303F || // CJK symbols and punctuation
		r >= 0x3099 && r <= 0x30FF || // kana's marks
		r >= 0x31C0 && r <= 0x31EF || // strokes
		r >= 0xFE10 && r <= 0xFE1F || r >= 0xFE30 && r <= 0xFE6F || // vertical and small forms
		r >= 0xFF01 && r <= 0xFF9F || r >= 0xFFE0 && r <= 0xFFE6) // full-width forms
}

// addPingFang adds to c the faces of the PingFang that macOS has
// downloaded below root, where no PingFang is installed and the file can be
// drawn with. The fonts for Han characters are then chosen as with any
// installed PingFang.
func (c *Catalog) addPingFang(root string) {
	if root == "" {
		return
	}
	if _, ok := sysfont.Match(c.all, []string{"PingFang SC"}, 400, false); ok {
		return
	}
	for _, path := range pingFangFiles(root) {
		faces := pingFangFaces(path)
		face, ok := sysfont.Match(faces, pingFangFamilies, 400, false)
		if !ok {
			continue
		}
		// The file has 78 MB, and most users never show a character of
		// it: fontFile maps it. Kept in c.files for open.
		b, err := fontFile(path)
		if err != nil {
			continue
		}
		col, err := sfnt.ParseCollection(b)
		if err != nil {
			continue
		}
		sf, err := col.Font(face.Index)
		if err != nil || !newFont(sf).draws("Aag0中") {
			continue
		}
		c.files[path], c.pingFang = col, path
		c.all = append(c.all, faces...)
		return
	}
}
