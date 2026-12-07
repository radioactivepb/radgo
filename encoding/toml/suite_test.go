package toml

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// loadSuite reads testdata/toml-test.tar.gz (toml-lang/toml-test).
func loadSuite(t *testing.T) map[string][]byte {
	f, err := os.Open("testdata/toml-test.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[strings.TrimPrefix(h.Name, "./")] = b
	}
	return files
}

func TestSuite(t *testing.T) {
	files := loadSuite(t)
	for _, ver := range []struct {
		name string
		v    Version
	}{{"1.1.0", V1_1}, {"1.0.0", V1_0}} {
		t.Run(ver.name, func(t *testing.T) {
			list := strings.Fields(string(files["tests/files-toml-"+ver.name]))
			nvalid, ninvalid := 0, 0
			for _, name := range list {
				if !strings.HasSuffix(name, ".toml") {
					continue
				}
				src, ok := files["tests/"+name]
				if !ok {
					t.Errorf("%s: missing from the archive", name)
					continue
				}
				m, err := parse(src, ver.v == V1_1)
				if strings.HasPrefix(name, "invalid/") {
					ninvalid++
					if err == nil {
						t.Errorf("%s: parsed, want error\n%s", name, src)
					}
					continue
				}
				nvalid++
				if err != nil {
					t.Errorf("%s: %v", name, err)
					continue
				}
				var want any
				if err := json.Unmarshal(files["tests/"+strings.TrimSuffix(name, ".toml")+".json"], &want); err != nil {
					t.Fatalf("%s: json: %v", name, err)
				}
				if err := compareTagged(m, want, ""); err != nil {
					t.Errorf("%s: %v", name, err)
					continue
				}
				// Round trip through the encoder.
				out, err := Marshal(m)
				if err != nil {
					t.Errorf("%s: Marshal: %v", name, err)
					continue
				}
				m2, err := parse(out, false)
				if err != nil {
					t.Errorf("%s: re-parse: %v\n%s", name, err, out)
					continue
				}
				if err := compareTagged(m2, want, ""); err != nil {
					t.Errorf("%s: round trip: %v\n%s", name, err, out)
				}
			}
			t.Logf("TOML %s: %d valid, %d invalid", ver.name, nvalid, ninvalid)
		})
	}
}

// compareTagged compares a parsed value with toml-test's tagged JSON.
func compareTagged(got, want any, path string) error {
	switch w := want.(type) {
	case []any:
		g, ok := got.([]any)
		if !ok {
			return fmt.Errorf("%s: got %T, want array", path, got)
		}
		if len(g) != len(w) {
			return fmt.Errorf("%s: got %d elements, want %d", path, len(g), len(w))
		}
		for i := range w {
			if err := compareTagged(g[i], w[i], path+"["+strconv.Itoa(i)+"]"); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		if typ, ok := w["type"].(string); ok && len(w) == 2 {
			if val, ok := w["value"].(string); ok {
				return compareScalar(got, typ, val, path)
			}
		}
		g, ok := got.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: got %T, want table", path, got)
		}
		if len(g) != len(w) {
			return fmt.Errorf("%s: got keys %v, want %v", path, keys(g), keys(w))
		}
		for k := range w {
			gv, ok := g[k]
			if !ok {
				return fmt.Errorf("%s: missing key %q (have %v)", path, k, keys(g))
			}
			if err := compareTagged(gv, w[k], path+"."+k); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("%s: unexpected JSON %T", path, want)
}

func keys(m map[string]any) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

func compareScalar(got any, typ, val, path string) error {
	bad := func() error {
		return fmt.Errorf("%s: got %T %#v, want %s %q", path, got, got, typ, val)
	}
	switch typ {
	case "string":
		if s, ok := got.(string); !ok || s != val {
			return bad()
		}
	case "integer":
		n, err := strconv.ParseInt(val, 10, 64)
		if g, ok := got.(int64); !ok || err != nil || g != n {
			return bad()
		}
	case "float":
		g, ok := got.(float64)
		if !ok {
			return bad()
		}
		switch val {
		case "nan", "+nan", "-nan":
			if !math.IsNaN(g) {
				return bad()
			}
			return nil
		case "inf", "+inf":
			if !math.IsInf(g, 1) {
				return bad()
			}
			return nil
		case "-inf":
			if !math.IsInf(g, -1) {
				return bad()
			}
			return nil
		}
		f, err := strconv.ParseFloat(val, 64)
		if err != nil || f != g {
			return bad()
		}
	case "bool":
		if b, ok := got.(bool); !ok || strconv.FormatBool(b) != val {
			return bad()
		}
	case "datetime":
		g, ok := got.(time.Time)
		w, err := time.Parse(time.RFC3339Nano, val)
		if !ok || err != nil || !g.Equal(w) {
			return bad()
		}
		_, go1 := g.Zone()
		_, wo := w.Zone()
		if go1 != wo {
			return bad()
		}
	case "datetime-local", "date-local", "time-local":
		w, err := parseDateTimeText([]byte(val))
		if err != nil || !reflect.DeepEqual(got, w) {
			return bad()
		}
	default:
		return fmt.Errorf("%s: unknown type %q", path, typ)
	}
	return nil
}
