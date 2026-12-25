package dirs

import (
	"path/filepath"
	"testing"
)

func TestCompareAccents(t *testing.T) {
	d := t.TempDir()
	composed, decomposed := filepath.Join(d, "caf\u00e9"), filepath.Join(d, "cafe\u0301")
	check(t, composed, decomposed, Same)
	mkdir(t, composed)
	check(t, composed, decomposed, Same)
	check(t, filepath.Join(decomposed, "new"), composed, Inside)
}
