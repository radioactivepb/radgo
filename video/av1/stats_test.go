//go:build av1wip

package av1

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// TestToolStats prints which coding tools the streams in $RADLIB_AV1_DIR
// use, to check what the reference comparison covers.
func TestToolStats(t *testing.T) {
	dir := os.Getenv("RADLIB_AV1_DIR")
	if dir == "" || os.Getenv("RADLIB_AV1_STATS") == "" {
		t.Skip("RADLIB_AV1_DIR or RADLIB_AV1_STATS not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.obu"))
	for _, f := range files {
		st := map[string]int{}
		blockHook = func(b *frameState) {
			h := b.fh
			if !b.isInter {
				return
			}
			st["inter"]++
			if b.useIntrabc {
				st["intrabc"]++
				return
			}
			if b.refFrame[1] > intraFrame {
				st[fmt.Sprintf("compound%d", b.compoundType)]++
			}
			if b.interintra {
				st[fmt.Sprintf("interintra-wedge%v", b.wedgeInterintra)]++
			}
			st[fmt.Sprintf("motion%d", b.motionMode)]++
			if b.skipMode {
				st["skipmode"]++
			}
			if h.gmType[b.refFrame[0]] > identity {
				st[fmt.Sprintf("gm%d", h.gmType[b.refFrame[0]])]++
			}
			if b.isScaled(b.refFrame[0]) {
				st["scaled"]++
			}
			if b.interpFilter[0] != b.interpFilter[1] {
				st["dualfilter"]++
			}
			st[fmt.Sprintf("filter%d", b.interpFilter[1])]++
			if h.segmentationEnabled {
				st["seg"]++
			}
		}
		data, _ := os.ReadFile(f)
		var d Decoder
		_, err := d.Decode(data)
		blockHook = nil
		var keys []string
		for k := range st {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		s := ""
		for _, k := range keys {
			s += fmt.Sprintf(" %s=%d", k, st[k])
		}
		t.Logf("%s err=%v:%s", filepath.Base(f), err, s)
	}
}
