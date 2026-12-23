//go:build windows

package netmon

import (
	"context"
	"testing"
	"time"
)

func TestWindowsNLM(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	src, err := openSource(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer src.close()
	if _, ok := src.(*nlmSource); !ok {
		t.Fatalf("source is %T, want the Network List Manager", src)
	}
	st, err := src.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", st)
	if st.Connectivity == Unknown {
		t.Error("NLM gave Unknown connectivity")
	}
}

func TestWindowsMonitor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	m, err := New(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", m.Status())
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	for range m.Changes() {
	}
	if _, err := Check(ctx); err != nil {
		t.Fatal(err)
	}
}
