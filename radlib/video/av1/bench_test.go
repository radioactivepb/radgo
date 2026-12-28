package av1

import (
	"os"
	"testing"
)

// BenchmarkPush decodes a clip for playback: a committed one, or the file
// that RADLIB_AV1_CLIP names.
func BenchmarkPush(b *testing.B) {
	name := os.Getenv("RADLIB_AV1_CLIP")
	if name == "" {
		name = "testdata/clip-svt.obu"
	}
	data, err := os.ReadFile(name)
	if err != nil {
		b.Fatal(err)
	}
	units := temporalUnits(data)
	frames := 0
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var d Decoder
		take := func(fs []*Frame, err error) {
			if err != nil {
				b.Fatal(err)
			}
			frames += len(fs)
			for _, f := range fs {
				f.Release()
			}
		}
		for _, u := range units {
			take(d.Push(u, 0))
		}
		take(d.Drain())
	}
	b.ReportMetric(float64(frames)/b.Elapsed().Seconds(), "frames/s")
}
