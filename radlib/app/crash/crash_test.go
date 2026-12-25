package crash

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"
)

// The tests crash a copy of the test binary: TestMain runs the child's
// part when CRASHTEST_MODE is set.
func TestMain(m *testing.M) {
	if mode := os.Getenv("CRASHTEST_MODE"); mode != "" {
		child(mode, os.Getenv("CRASHTEST_DIR"))
		os.Exit(3) // not reached in crash modes
	}
	os.Exit(m.Run())
}

type point struct{ X int }

func child(mode, dir string) {
	rec, err := Init("", &Options{Dir: dir, Version: "1.2.3", LogLines: 5})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(4)
	}
	log := slog.New(rec.Handler(nil))
	home, _ := os.UserHomeDir()
	for i := 0; i < 12; i++ {
		log.Info(fmt.Sprintf("line %d", i), "path", filepath.Join(home, "secret.txt"))
	}
	switch mode {
	case "panic":
		go func() { panic("boom") }()
	case "gopanic":
		Go(func() { panic(point{42}) })
	case "fatal":
		debug.SetMaxStack(1 << 20)
		var f func(int) int
		f = func(n int) int { return f(n+1) + 1 }
		f(0)
	case "close":
		rec.Close()
		os.Exit(0)
	case "exit":
		os.Exit(0)
	case "hold":
		fmt.Println("ready")
		bufio.NewReader(os.Stdin).ReadString('\n')
		os.Exit(0)
	}
	time.Sleep(time.Minute)
}

func childCmd(t *testing.T, mode, dir string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "CRASHTEST_MODE="+mode, "CRASHTEST_DIR="+dir)
	return cmd
}

func runChild(t *testing.T, mode, dir string, wantCrash bool) {
	t.Helper()
	cmd := childCmd(t, mode, dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if crashed := err != nil; crashed != wantCrash {
		t.Fatalf("child %s: err %v, want crash %v; stderr:\n%s", mode, err, wantCrash, stderr.Bytes())
	}
}

// reader is a Recorder for reading reports that does not take the
// test process's crash output.
func reader(t *testing.T, o Options) *Recorder {
	t.Helper()
	r, err := newRecorder("", &o, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.remove() })
	return r
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func onlyReport(t *testing.T, dir string) *Report {
	t.Helper()
	reps, err := reader(t, Options{Dir: dir, LogLines: 5}).Pending()
	if err != nil {
		t.Fatal(err)
	}
	if len(reps) != 1 {
		t.Fatalf("got %d reports, want 1", len(reps))
	}
	return reps[0]
}

func TestPanicReport(t *testing.T) {
	dir := t.TempDir()
	runChild(t, "panic", dir, true)
	rep := onlyReport(t, dir)
	if !strings.HasPrefix(rep.Stack, "panic: boom") || !strings.Contains(rep.Stack, "goroutine ") {
		t.Errorf("Stack = %q", rep.Stack)
	}
	if rep.Version != "1.2.3" || rep.OS != runtime.GOOS || rep.Arch != runtime.GOARCH || rep.GoVersion != runtime.Version() {
		t.Errorf("header = %q %q %q %q", rep.Version, rep.OS, rep.Arch, rep.GoVersion)
	}
	if rep.Start.IsZero() || rep.Uptime < 0 || rep.Uptime > time.Minute || rep.Panic != "" || rep.Truncated {
		t.Errorf("Start %v Uptime %v Panic %q Truncated %v", rep.Start, rep.Uptime, rep.Panic, rep.Truncated)
	}
	if !strings.Contains(rep.Build, "path\t") {
		t.Errorf("Build = %q", rep.Build)
	}
	if len(rep.Log) != 5 || !strings.Contains(rep.Log[0], `msg="line 7"`) || !strings.Contains(rep.Log[4], `msg="line 11"`) {
		t.Fatalf("Log = %q", rep.Log)
	}
	if home, _ := os.UserHomeDir(); len(home) > 3 {
		if want := filepath.Join("~", "secret.txt"); !strings.Contains(rep.Log[4], want) || strings.Contains(rep.Log[4], home) {
			t.Errorf("home not redacted: %q", rep.Log[4])
		}
	}
	txt := rep.String()
	for _, want := range []string{"Crash report " + rep.ID, "Version: 1.2.3", "panic: boom", "Last log lines:", "Build:"} {
		if !strings.Contains(txt, want) {
			t.Errorf("text lacks %q:\n%s", want, txt)
		}
	}
	// Uptime is not in the JSON: it is time minus start.
	js, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(js); !strings.Contains(s, `"start":`) || !strings.Contains(s, `"time":`) || strings.Contains(s, `"uptime":`) || strings.Contains(s, `"Uptime":`) {
		t.Errorf("JSON = %s", s)
	}
	// A report read back from JSON reads as the one written.
	var back Report
	if err := json.Unmarshal(js, &back); err != nil {
		t.Fatal(err)
	}
	if got := back.String(); got != txt {
		t.Errorf("text after JSON:\n%s\nwant:\n%s", got, txt)
	}
	if err := rep.Delete(); err != nil {
		t.Fatal(err)
	}
	if names := files(t, dir); len(names) != 1 { // the reader's own file
		t.Errorf("left after Delete: %v", names)
	}
	if err := rep.Delete(); err != nil {
		t.Errorf("second Delete: %v", err)
	}
}

func TestGoPanicValue(t *testing.T) {
	dir := t.TempDir()
	runChild(t, "gopanic", dir, true)
	rep := onlyReport(t, dir)
	if rep.Panic != "{X:42}" {
		t.Errorf("Panic = %q", rep.Panic)
	}
	if !strings.HasPrefix(rep.Stack, "panic: ") || strings.Contains(rep.Stack, panicPrefix) {
		t.Errorf("Stack = %q", rep.Stack)
	}
}

func TestFatalError(t *testing.T) {
	dir := t.TempDir()
	runChild(t, "fatal", dir, true)
	rep := onlyReport(t, dir)
	// The runtime writes the "fatal error: ..." line to standard error
	// only (it prints it before it marks the thread as dying), so the
	// report starts at the stack trace.
	if !strings.HasPrefix(rep.Stack, "runtime stack:") || !strings.Contains(rep.Stack, "goroutine ") {
		t.Errorf("Stack = %.300q", rep.Stack)
	}
}

func TestCleanExit(t *testing.T) {
	dir := t.TempDir()
	runChild(t, "close", dir, false)
	if names := files(t, dir); len(names) != 0 {
		t.Errorf("left after Close: %v", names)
	}
	runChild(t, "exit", dir, false)
	if names := files(t, dir); len(names) != 3 {
		t.Fatalf("after os.Exit: %v, want .crash and two logs", names)
	}
	reps, err := reader(t, Options{Dir: dir}).Pending()
	if err != nil || len(reps) != 0 {
		t.Fatalf("Pending = %v, %v", reps, err)
	}
	if names := files(t, dir); len(names) != 1 { // the reader's own file
		t.Errorf("stale run not removed: %v", names)
	}
}

func TestRunningCopySkipped(t *testing.T) {
	dir := t.TempDir()
	cmd := childCmd(t, "hold", dir)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "ready\n" {
		in.Close()
		cmd.Wait()
		t.Fatalf("child: %q %v", line, err)
	}
	r := reader(t, Options{Dir: dir})
	reps, err := r.Pending()
	if err != nil || len(reps) != 0 {
		t.Errorf("Pending = %v, %v", reps, err)
	}
	if names := files(t, dir); len(names) != 4 {
		t.Errorf("running copy's files touched: %v", names)
	}
	in.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	r.sweep()
	if names := files(t, dir); len(names) != 1 {
		t.Errorf("after the copy exited: %v", names)
	}
}

// writeRun writes a finished run's .crash file as Init and the runtime
// would.
func writeRun(t *testing.T, dir, id, body string) {
	t.Helper()
	h, _ := json.Marshal(header{Version: "9", OS: "plan9", Start: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)})
	if err := os.WriteFile(filepath.Join(dir, id+crashExt), []byte(headerPrefix+string(h)+"\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMaxReports(t *testing.T) {
	dir := t.TempDir()
	for i := 10; i < 25; i++ {
		writeRun(t, dir, fmt.Sprintf("20261218T1000%02dZ-00000000", i), "panic: x\n")
	}
	writeRun(t, dir, "20261218T100030Z-00000000", "") // clean exit
	reps, err := reader(t, Options{Dir: dir, MaxReports: 3}).Pending()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range reps {
		ids = append(ids, r.ID)
	}
	want := []string{"20261218T100024Z-00000000", "20261218T100023Z-00000000", "20261218T100022Z-00000000"}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if names := files(t, dir); len(names) != 4 {
		t.Errorf("files = %v", names)
	}
}

func TestTruncated(t *testing.T) {
	dir := t.TempDir()
	writeRun(t, dir, "a", "panic: x\n"+strings.Repeat("y", 5000)+"\n")
	reps, err := reader(t, Options{Dir: dir, MaxSize: 1000}).Pending()
	if err != nil || len(reps) != 1 {
		t.Fatal(reps, err)
	}
	if r := reps[0]; !r.Truncated || len(r.Stack) > 1000 || !strings.HasPrefix(r.Stack, "panic: x") {
		t.Errorf("Truncated %v, len %d", r.Truncated, len(r.Stack))
	}
	// Far over the limit: the read itself stops.
	writeRun(t, dir, "a", strings.Repeat("z", maxHeader+maxPanic+5000))
	reps, err = reader(t, Options{Dir: dir, MaxSize: 1000}).Pending()
	if err != nil || len(reps) != 1 || !reps[0].Truncated || len(reps[0].Stack) > 1000 {
		t.Errorf("big file: %v %v", reps, err)
	}
}

func TestNoHeader(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "b.crash"), []byte("fatal error: x\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "c.crash"), []byte(headerPrefix+"{bad\nfatal error: y"), 0o600)
	os.WriteFile(filepath.Join(dir, "d.crash"), []byte(headerPrefix+"{}"), 0o600) // header cut: no crash
	reps, err := reader(t, Options{Dir: dir}).Pending()
	if err != nil || len(reps) != 2 {
		t.Fatal(reps, err)
	}
	if reps[0].Stack != "fatal error: y" || !reps[0].Start.IsZero() || reps[1].Stack != "fatal error: x" {
		t.Errorf("stacks %q %q", reps[0].Stack, reps[1].Stack)
	}
	if !strings.Contains(reps[1].String(), "Crashed: ") {
		t.Error(reps[1].String())
	}
}

// readLog reads only the end of a large file, skips lines that are too
// long to be ours without giving up on the rest, and keeps the newest n.
func TestReadLogBounded(t *testing.T) {
	base := filepath.Join(t.TempDir(), "run")
	log0 := "1 old\n" + strings.Repeat("x", maxLogRead+100) + "\n2 b\n3 c\n"
	log1 := "4 d\n" + strings.Repeat("y", maxLogLine+100) + "\n5 e\n"
	if err := os.WriteFile(base+".log0", []byte(log0), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base+".log1", []byte(log1), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readLog(base, 3)
	if want := []string{"c", "d", "e"}; err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("readLog = %q, %v; want %q", got, err, want)
	}
	got, err = readLog(base, 10)
	if want := []string{"b", "c", "d", "e"}; err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("readLog(10) = %q, %v; want %q (the start of a large file is not read)", got, err, want)
	}
}

func TestRing(t *testing.T) {
	base := filepath.Join(t.TempDir(), "run")
	g := &ring{base: base, lines: 3}
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(g, "rec %d\n", i)
		got, err := readLog(base, 3)
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for j := max(1, i-2); j <= i; j++ {
			want = append(want, fmt.Sprintf("rec %d", j))
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("after %d: %q, want %q", i, got, want)
		}
	}
	fmt.Fprintf(g, "%s\n", strings.Repeat("é", maxLogLine))
	got, _ := readLog(base, 3)
	if l := got[2]; len(l) > maxLogLine || !strings.HasSuffix(l, "...") {
		t.Errorf("long line kept as %d bytes", len(l))
	}
	g.close()
	if n, err := fmt.Fprintln(g, "after close"); n == 0 || err != nil {
		t.Errorf("write after close: %d %v", n, err)
	}
}

func TestHandler(t *testing.T) {
	dir := t.TempDir()
	r := reader(t, Options{Dir: dir, LogLines: 10, LogLevel: slog.LevelDebug})
	var next bytes.Buffer
	h := r.Handler(slog.NewTextHandler(&next, &slog.HandlerOptions{Level: slog.LevelWarn}))
	log := slog.New(h).With("app", "x").WithGroup("g")
	if !h.Enabled(t.Context(), slog.LevelDebug) || h.Enabled(t.Context(), slog.LevelDebug-1) {
		t.Error("Enabled")
	}
	log.Debug("quiet", "k", 1)
	log.Warn("loud", "k", 2)
	got, err := readLog(filepath.Join(dir, r.id), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !strings.Contains(got[0], `msg=quiet app=x g.k=1`) || !strings.Contains(got[1], `msg=loud app=x g.k=2`) {
		t.Errorf("kept %q", got)
	}
	if s := next.String(); strings.Contains(s, "quiet") || !strings.Contains(s, "msg=loud app=x g.k=2") {
		t.Errorf("next got %q", s)
	}

	// LogLines < 0: only next sees records, and no files are made.
	dir2 := t.TempDir()
	r2 := reader(t, Options{Dir: dir2, LogLines: -1})
	next.Reset()
	slog.New(r2.Handler(slog.NewTextHandler(&next, nil))).Info("hi")
	if !strings.Contains(next.String(), "msg=hi") || len(files(t, dir2)) != 1 {
		t.Errorf("next %q, files %v", next.String(), files(t, dir2))
	}
	if r2.Handler(nil).Enabled(t.Context(), slog.LevelError) {
		t.Error("handler with nothing to do is enabled")
	}
}

func TestInitActive(t *testing.T) {
	dir := t.TempDir()
	rec, err := Init("", &Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Init("", &Options{Dir: dir}); !errors.Is(err, ErrActive) {
		t.Errorf("second Init: %v", err)
	}
	if rec.Dir() != dir {
		t.Errorf("Dir = %q", rec.Dir())
	}
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rec.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, err := rec.Pending(); !errors.Is(err, ErrClosed) {
		t.Errorf("Pending after Close: %v", err)
	}
	rec, err = Init("", &Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	rec.Close()
	if names := files(t, dir); len(names) != 0 {
		t.Errorf("left: %v", names)
	}
	if _, err := Init("", nil); err == nil {
		t.Error("Init with no name and no Dir succeeded")
	}
}

// Init and Close from many goroutines: each Init either wins or gets
// ErrActive and leaves no files, and at the end nothing is active or left.
func TestInitCloseConcurrent(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				rec, err := Init("", &Options{Dir: dir, LogLines: -1})
				if errors.Is(err, ErrActive) {
					continue
				}
				if err != nil {
					t.Error(err)
					return
				}
				if active.Load() != rec {
					t.Error("Init returned a Recorder that is not active")
				}
				if err := rec.Close(); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if active.Load() != nil {
		t.Error("a Recorder still active")
	}
	if names := files(t, dir); len(names) != 0 {
		t.Errorf("left: %v", names)
	}
}

// A ".crash-new" file left by an Init that died before renaming it is
// removed once it is old and unlocked; a new or locked one is left alone.
func TestStaleNewRemoved(t *testing.T) {
	if !lockAfterOpen {
		t.Skip("no .crash-new files on this system")
	}
	dir := t.TempDir()
	old := time.Now().Add(-2 * staleNew)
	mk := func(id string, age time.Time) string {
		p := filepath.Join(dir, id+newExt)
		if err := os.WriteFile(p, []byte(headerPrefix+"{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, age, age); err != nil {
			t.Fatal(err)
		}
		return p
	}
	stale, fresh, locked := mk("stale", old), mk("fresh", time.Now()), mk("locked", old)
	f, err := os.Open(locked)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := lockOwn(f); err != nil {
		t.Fatal(err)
	}
	if _, err := reader(t, Options{Dir: dir}).Pending(); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{stale: false, fresh: true, locked: true} {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s exists: %v, want %v", filepath.Base(p), err == nil, want)
		}
	}
}

func TestRedact(t *testing.T) {
	extra := func(s string) string { return strings.ReplaceAll(s, "alice", "USER") }
	for _, c := range []struct{ home, goos, in, want string }{
		{"/home/al", "linux", "/home/al/x /home/alice/y /x/home/al:", "~/x /home/USER/y /x/home/al:"},
		{"/home/al", "linux", "/HOME/AL/x", "/HOME/AL/x"},
		{"/Users/al", "darwin", "/users/AL/x", "~/x"},
		{`C:\Users\al`, "windows", `c:\users\al\x C:/Users/al/y`, `~\x ~/y`},
		// quoted by %q or slog's TextHandler, once and twice
		{`C:\Users\al`, "windows", `path="C:\\Users\\al\\My Documents\\a" C:\\Users\\alan "C:\\Users\\al"`, `path="~\\My Documents\\a" C:\\Users\\alan "~"`},
		{`C:\Users\Al B`, "windows", `msg="open \"C:\\\\Users\\\\al b\\\\x\"" C:\Users/Al B/y`, `msg="open \"~\\\\x\"" ~/y`},
		{`\\srv\home\al`, "windows", `\\srv\home\al\x "\\\\srv\\home\\al\\x" //srv/home/al/x`, `~\x "~\\x" ~/x`},
		{`C:\`, "windows", `C:\Windows\x`, `C:\Windows\x`},
		{"/home/\xff", "linux", "/home/\xff/x", "~/x"},
		{"/home/a.l", "linux", "/home/a.l /home/a-l /home/a.l/x", "~ /home/a-l ~/x"},
		{"/", "linux", "/x", "/x"},
		{"", "linux", "/home/alice", "/home/USER"},
	} {
		// newRedactor cleans home with the host's filepath, so Unix homes
		// only make sense on a Unix host; the Windows case works anywhere
		// since Unix filepath leaves backslashes alone.
		if runtime.GOOS == "windows" && c.goos != "windows" {
			continue
		}
		if got := newRedactor(c.home, c.goos, extra)(c.in); got != c.want {
			t.Errorf("%s %s %q = %q, want %q", c.home, c.goos, c.in, got, c.want)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(headerPrefix + `{"version":"1"}` + "\n" + panicPrefix + `"x"` + "\npanic: x\n"))
	f.Add([]byte("panic: y"))
	f.Fuzz(func(t *testing.T, data []byte) {
		rep := parse(data, 100, false)
		if len(rep.Stack) > 100 {
			t.Fatalf("Stack %d bytes", len(rep.Stack))
		}
		hasCrash(data)
		_ = rep.String()
	})
}
