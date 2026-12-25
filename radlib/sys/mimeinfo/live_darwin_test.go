//go:build darwin

package mimeinfo

// The live test on macOS: each file's type as Spotlight's importer says
// it (mdls), turned into a MIME type by the UniformTypeIdentifiers
// framework, against TypeOfFile; the descriptions and IsA against the
// same framework and mdls's type tree; contents against file(1).

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

func liveTool(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out)), err
}

// liveUTI returns the file's type identifier and what it conforms to
// (itself included), from mdls, or from NSURL when Spotlight gives none.
func liveUTI(path string) (uti string, tree []string, source string) {
	uti, err := liveTool("mdls", "-raw", "-name", "kMDItemContentType", path)
	if err == nil && uti != "(null)" && uti != "" && !strings.ContainsAny(uti, " :") {
		list, _ := liveTool("mdls", "-raw", "-name", "kMDItemContentTypeTree", path)
		return uti, strings.FieldsFunc(list, func(r rune) bool { return strings.ContainsRune("()\", \t\n\x00", r) }), "mdls"
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	key := objc.Global("NSURLTypeIdentifierKey")
	if key == 0 {
		return "", nil, "none"
	}
	keys := objc.Class("NSArray").Send("arrayWithObject:", key)
	v := objc.FileURL(path).Send("resourceValuesForKeys:error:", keys, objc.ID(0)).Send("objectForKey:", key)
	return v.GoString(), nil, "NSURL"
}

// liveType is what UniformTypeIdentifiers says about one type.
type liveType struct {
	id, mime, description string
	mimeTags              []string
}

// liveLookup asks UTType's class method sel ("typeWithIdentifier:" or
// "typeWithMIMEType:") about arg. A made-up ("dyn.") type counts as none.
func liveLookup(sel, arg string) (liveType, bool) {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	u := objc.Class("UTType").Send(sel, objc.String(arg))
	t := liveType{id: u.Send("identifier").GoString()}
	if u == 0 || strings.HasPrefix(t.id, "dyn.") {
		return liveType{}, false
	}
	t.mime = u.Send("preferredMIMEType").GoString()
	t.description = u.Send("localizedDescription").GoString()
	for _, s := range u.Send("tags").Send("objectForKey:", objc.String("public.mime-type")).Items() {
		t.mimeTags = append(t.mimeTags, s.GoString())
	}
	return t, true
}

func TestLiveMimeinfoDarwin(t *testing.T) {
	liveEnabled(t)
	if err := objc.Framework("UniformTypeIdentifiers"); err != nil {
		t.Skipf("UniformTypeIdentifiers: %v", err)
	}
	files := liveWrite(t)
	compared := 0
	for _, ext := range liveExtensions {
		path := files[ext]
		got, err := TypeOfFile(path)
		if err != nil {
			t.Error(err)
			continue
		}
		uti, tree, source := liveUTI(path)
		sys, ok := liveLookup("typeWithIdentifier:", uti)
		kind, _ := liveTool("mdls", "-raw", "-name", "kMDItemKind", path)
		line := fmt.Sprintf(".%-10s package %q (%q); %s %q, MIME %q (tags %q), %q; kind %q",
			ext, got, Comment(got, ""), source, uti, sys.mime, sys.mimeTags, sys.description, kind)
		t.Log(line)
		if !ok {
			continue
		}
		back, known := liveLookup("typeWithMIMEType:", got)
		if sys.mime != "" {
			compared++
			same := strings.EqualFold(got, sys.mime) ||
				slices.ContainsFunc(sys.mimeTags, func(m string) bool { return strings.EqualFold(m, got) }) ||
				known && back.id == sys.id
			if !same {
				t.Errorf(".%s: package says %q, macOS %q for %s", ext, got, sys.mime, sys.id)
			}
		}
		if !known {
			continue
		}
		// The description is the one of the MIME type's preferred type,
		// which for a few types is not the file's own.
		if c := Comment(got, ""); !strings.EqualFold(c, back.description) && !strings.EqualFold(c, sys.description) {
			t.Errorf(".%s: Comment(%q) = %q, macOS says %q", ext, got, c, back.description)
		}
		if back.id != sys.id || len(tree) == 0 {
			continue
		}
		for _, parent := range []string{"application/xml", "application/zip", "application/json",
			"application/pdf", "application/gzip", "video/mp4", "audio/mp4"} {
			p, ok := liveLookup("typeWithMIMEType:", parent)
			if !ok {
				continue
			}
			want := slices.Contains(tree, p.id)
			if is := IsA(got, parent); is != want {
				t.Errorf("IsA(%q, %q) = %v, but the type tree of %s is %q", got, parent, is, uti, tree)
			}
		}
	}
	t.Logf("%d extensions compared with a MIME type macOS has", compared)
	if compared == 0 {
		t.Error("nothing to compare: macOS gave no types")
	}
	liveContentCheck(t, func(path string) string {
		typ, err := liveTool("file", "-b", "--mime-type", path)
		if err != nil {
			return "file(1): " + err.Error()
		}
		enc, _ := liveTool("file", "-b", "--mime-encoding", path)
		uti, _, source := liveUTI(path)
		return fmt.Sprintf("file(1) %q %s; %s %q", typ, enc, source, uti)
	})
}
