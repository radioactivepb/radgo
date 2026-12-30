package media_test

import (
	"math"
	"math/big"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

func TestTimeBaseConversion(t *testing.T) {
	for _, scale := range []int64{44100, 48000, 90000, 10_000_000_000, math.MaxInt64} {
		for _, v := range []int64{0, 1, -1, scale - 1, 1 - scale, 999999999, -999999999, math.MaxInt64, math.MinInt64} {
			var z big.Int
			z.Quo(z.Mul(big.NewInt(v), big.NewInt(1e9)), big.NewInt(scale))
			if got := media.ToDuration(v, scale); z.IsInt64() && int64(got) != z.Int64() {
				t.Errorf("ToDuration(%d, %d) = %d, want %s", v, scale, got, &z)
			}
			z.Div(z.Mul(big.NewInt(v), big.NewInt(scale)), big.NewInt(1e9))
			if got := media.FromDuration(time.Duration(v), scale); z.IsInt64() && got != z.Int64() {
				t.Errorf("FromDuration(%d, %d) = %d, want %s", v, scale, got, &z)
			}
		}
	}
}
