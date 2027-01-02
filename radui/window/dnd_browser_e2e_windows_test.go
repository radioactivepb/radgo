//go:build windows

package window

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

var (
	kernel32e2e   = win32.NewDLL("kernel32.dll")
	procCreateJob = kernel32e2e.Proc("CreateJobObjectW")
	procAssignJob = kernel32e2e.Proc("AssignProcessToJobObject")
	procEndJob    = kernel32e2e.Proc("TerminateJobObject")
	procQueryJob  = kernel32e2e.Proc("QueryInformationJobObject")
	procResumeAll = win32.NewDLL("ntdll.dll").Proc("NtResumeProcess")
)

// startTree starts cmd in a job of its own, so that all the processes it
// starts, and only those, are ended with the test, which waits for them.
func startTree(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	const createSuspended, processAll = 0x4, 0x1F0FFF
	job, _, err := procCreateJob.Call(0, 0)
	if job == 0 {
		t.Fatalf("CreateJobObject: %v", err)
	}
	t.Cleanup(func() { syscall.CloseHandle(syscall.Handle(job)) })
	// Suspended until it is in the job, or an early child would escape.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createSuspended}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		procEndJob.Call(job, 1)
		cmd.Process.Kill() // if it never got into the job
		cmd.Wait()
		// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION
		var info struct {
			times                             [4]int64
			faults, total, active, terminated uint32
		}
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			const basicAccounting = 1
			r, _, _ := procQueryJob.Call(job, basicAccounting, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 0)
			if r == 0 || info.active == 0 {
				break
			}
		}
		time.Sleep(500 * time.Millisecond) // their files are closed just after
	})
	p, err := syscall.OpenProcess(processAll, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(p)
	if r, _, err := procAssignJob.Call(job, uintptr(p)); r == 0 {
		t.Fatalf("AssignProcessToJobObject: %v", err)
	}
	if r, _, _ := procResumeAll.Call(uintptr(p)); int32(r) < 0 {
		t.Fatalf("NtResumeProcess: %#x", uint32(r))
	}
}

// browserPage fills the window with a drop zone that reports what is
// dropped on it, and has a picture to drag out and an element that gives a
// file, which the browser downloads when it is dropped.
const browserPage = `<!DOCTYPE html>
<title>radui drag test</title>
<style>html,body{margin:0;height:100%}#zone{width:100%;height:100%;background:#dfe}
img{position:absolute;left:20px;top:20px;width:160px;height:160px}
#file{position:absolute;left:220px;top:20px;width:160px;height:160px;background:#fc8}</style>
<div id="zone"><img src="/img.png" draggable="true"><div id="file" draggable="true"></div></div>
<script>
document.getElementById("file").addEventListener("dragstart", e =>
  e.dataTransfer.setData("DownloadURL", "image/png:radui-test.png:" + location.origin + "/slow.png"));
const post = (path, v) => fetch(path, {method: "POST", body: JSON.stringify(v)});
let last = "", overs = 0;
const saw = what => { if (what !== last) post("/saw", last = what); };
addEventListener("dragenter", () => saw("dragenter"));
addEventListener("dragleave", () => saw("dragleave"));
addEventListener("dragover", e => {
  e.preventDefault();
  saw("dragover");
  // The second one: the browser has the page's answer to the first.
  if (++overs == 2) post("/over", overs);
});
addEventListener("drop", async e => {
  e.preventDefault();
  saw("drop");
  const types = [...e.dataTransfer.types];
  const files = [...e.dataTransfer.files];
  const out = [];
  for (const f of files)
    out.push({name: f.name, type: f.type, size: f.size, data: [...new Uint8Array(await f.arrayBuffer())]});
  post("/drop", {types, files: out});
});
document.querySelector("img").decode().then(() => setTimeout(() => post("/ready", {
  x: screenX, y: screenY, outerW: outerWidth, outerH: outerHeight,
  innerW: innerWidth, innerH: innerHeight, scale: devicePixelRatio}), 500));
</script>`

var (
	user32Browser  = win32.NewDLL("user32.dll")
	procFindWindow = user32Browser.Proc("FindWindowW")
	procClassName  = user32Browser.Proc("GetClassNameW")
	procTitle      = user32Browser.Proc("InternalGetWindowText") // does not wait for the window's thread
)

// windowNameAt names the top-level window at screen point p by class and
// title.
func windowNameAt(p [2]float64) string {
	x, y := uint32(int32(p[0])), uint32(int32(p[1]))
	var h uintptr
	if unsafe.Sizeof(uintptr(0)) == 4 { // POINT by value: two stack words
		h, _, _ = procDropWindowAt.Call(uintptr(x), uintptr(y))
	} else {
		h, _, _ = procDropWindowAt.Call(uintptr(uint64(x) | uint64(y)<<32))
	}
	const gaRoot = 2
	if top, _, _ := procDropWindowTop.Call(h, gaRoot); top != 0 {
		h = top
	}
	text := func(p *win32.Proc) string {
		var buf [256]uint16
		n, _, _ := p.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		return syscall.UTF16ToString(buf[:min(int(n), len(buf))])
	}
	return fmt.Sprintf("window class %q, title %q", text(procClassName), text(procTitle))
}

// watchFeedback keeps in effect what the target under the pointer last
// said it does with a drag that w's app started, from IDropSource's
// GiveFeedback, until the test ends.
func watchFeedback(t *testing.T, w *Window, effect *atomic.Uint32) {
	const giveFeedback = 4 // its place in the table
	old := dropSourceVtbl[giveFeedback]
	seen := syscall.NewCallback(func(_, e uintptr) uintptr {
		effect.Store(uint32(e))
		return hrDragDropSDefaultCursors
	})
	set := func(f uintptr) { w.be.(winWin).call(func() { dropSourceVtbl[giveFeedback] = f }) }
	set(seen)
	t.Cleanup(func() { set(old) })
}

type browserWindow struct {
	X, Y, OuterW, OuterH, InnerW, InnerH, Scale float64
}

// at is the screen point, in device pixels, of x, y of the page.
func (b browserWindow) at(x, y float64) [2]float64 {
	border := max((b.OuterW-b.InnerW)/2, 0)
	return [2]float64{(b.X + border + x) * b.Scale, (b.Y + b.OuterH - b.InnerH - border + y) * b.Scale}
}

type browserDrop struct {
	Types []string
	Files []struct {
		Name, Type string
		Size       int
		Data       []int
	}
}

// TestWinDragImageToBrowserE2E drags an image out of a window onto a web
// page with the real mouse, and the page's picture and a file it has yet
// to download into the window (#119, #65, #241). RADUI_E2E_BROWSER names a Chromium-based browser's exe; without
// it nothing is started, so nobody's own browser is by accident.
func TestWinDragImageToBrowserE2E(t *testing.T) {
	exe := os.Getenv("RADUI_E2E_BROWSER")
	if exe == "" {
		t.Skip("set RADUI_E2E_BROWSER to a Chromium-based browser's exe to run")
	}
	if _, err := os.Stat(exe); err != nil {
		t.Fatalf("RADUI_E2E_BROWSER: %v", err)
	}
	testutil.NeedMouse(t)

	img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	for i := range 40 {
		for j := range 40 {
			img.SetNRGBA(i, j, color.NRGBA{R: uint8(6 * i), G: uint8(6 * j), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	pngData := buf.Bytes()

	ready := make(chan browserWindow, 1)
	drops := make(chan browserDrop, 1)
	over := make(chan struct{}, 1) // the page has the drag
	var sawMu sync.Mutex
	var saw []string // the drag events of the page, in the order they came in
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, browserPage) })
	mux.HandleFunc("/img.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(pngData)
	})
	mux.HandleFunc("/slow.png", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(2 * time.Second)
		w.Header().Set("Content-Type", "image/png")
		w.Write(pngData)
	})
	mux.HandleFunc("/ready", func(_ http.ResponseWriter, r *http.Request) {
		var v browserWindow
		if json.NewDecoder(r.Body).Decode(&v) == nil {
			select {
			case ready <- v:
			default:
			}
		}
	})
	mux.HandleFunc("/over", func(http.ResponseWriter, *http.Request) {
		select {
		case over <- struct{}{}:
		default:
		}
	})
	mux.HandleFunc("/saw", func(_ http.ResponseWriter, r *http.Request) {
		var v string
		if json.NewDecoder(r.Body).Decode(&v) == nil {
			sawMu.Lock()
			saw = append(saw, v)
			sawMu.Unlock()
		}
	})
	mux.HandleFunc("/drop", func(_ http.ResponseWriter, r *http.Request) {
		var v browserDrop
		if json.NewDecoder(r.Body).Decode(&v) == nil {
			select {
			case drops <- v:
			default:
			}
		}
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })

	// First the folder, so that it is removed after the browser ended.
	profile := t.TempDir()
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(a.Close)
	// A profile of its own keeps it apart from a browser that is open, and
	// it signs in to and fetches nothing.
	startTree(t, exec.Command(exe, "--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check",
		"--disable-sync", "--disable-extensions", "--disable-background-networking",
		"--new-window", "--window-position=0,0", "--window-size=600,600", "--app=http://"+l.Addr().String()+"/"))
	var page browserWindow
	select {
	case page = <-ready:
	case <-time.After(60 * time.Second):
		t.Fatal("the browser did not load the page")
	}
	w, err := a.NewWindow(Options{Title: "radui drag", Width: 300, Height: 300, Positioned: true, ScreenX: 650, ScreenY: 60})
	if err != nil {
		t.Fatal(err)
	}
	w.Framebuffer().Clear(gfx.RGB(200, 220, 255))
	if err := w.Present(); err != nil {
		t.Fatal(err)
	}

	var (
		out, pressed, started bool // dragging out of w
		take                  = MimePNG
		mimes                 []string
		dropped               *DropEvent
		ended                 *DragEndEvent
	)
	run := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for ev := range a.PollTimeout(10 * time.Millisecond) {
				switch e := ev.(type) {
				case ButtonEvent:
					pressed = e.Pressed
				case PointerEvent:
					if out && pressed && !started && e.Kind == PointerMove {
						started = w.StartDrag(map[string][]byte{MimePNG: pngData})
						if !started {
							t.Error("StartDrag refused")
							pressed = false
						}
					}
				case DropEvent:
					switch e.Kind {
					case DropEnter:
						mimes = e.Mimes
						w.AcceptDrop(take)
					case DropMove:
						w.AcceptDrop(take)
					case DropDrop:
						dropped = &e
					}
				case DragEndEvent:
					ended = &e
				}
			}
		}
	}
	// inW is the screen point of x, y of the window, in logical pixels.
	inW := func(x, y float64) [2]float64 {
		p := win32.ClientToScreen(win32.HWND(w.Native()), win32.Point{X: int32(x * w.Scale()), Y: int32(y * w.Scale())})
		return [2]float64{float64(p.X), float64(p.Y)}
	}
	click := func(at [2]float64) {
		testutil.PostMouse(testutil.MouseMove, at[0], at[1])
		testutil.PostMouse(testutil.MouseDown, at[0], at[1])
		run(100 * time.Millisecond)
		testutil.PostMouse(testutil.MouseUp, at[0], at[1])
		run(500 * time.Millisecond)
	}
	// Nothing may come over the two windows: on GitHub's machines a
	// terminal does. The page's title is its window's.
	title, err := syscall.UTF16PtrFromString("radui drag test")
	if err != nil {
		t.Fatal(err)
	}
	browser, _, _ := procFindWindow.Call(0, uintptr(unsafe.Pointer(title)))
	if browser == 0 {
		t.Error("the browser's window was not found")
	}
	for _, h := range []uintptr{browser, w.Native()} {
		const asyncWindowPos = 0x4000 // SWP_ASYNCWINDOWPOS: our UI thread runs only while the app polls
		win32.SetWindowPos(win32.HWND(h), win32.HWND_TOPMOST, 0, 0, 0, 0,
			win32.SWP_NOMOVE|win32.SWP_NOSIZE|win32.SWP_NOACTIVATE|asyncWindowPos)
	}
	run(500 * time.Millisecond)
	click(inW(150, 150))

	// The browser asks the page what it does with the drag, and answers
	// OLE from what it heard last. A release before the page's answer is
	// there makes no drop: the copy cursor alone doesn't tell, as a
	// browser shows it for files over any page. So wait for both, as a
	// person holds still over the target.
	var effect atomic.Uint32
	watchFeedback(t, w, &effect)
	to, under := page.at(page.InnerW/2, page.InnerH*3/4), ""
	release := func() {
		start, asked := time.Now(), false
		for k := 0; (effect.Load()&dropEffectCopy == 0 || !asked) && time.Since(start) < 10*time.Second; k++ {
			select {
			case <-over:
				asked = true
			default:
			}
			testutil.PostMouse(testutil.MouseDrag, to[0]+float64(k%2), to[1])
			time.Sleep(20 * time.Millisecond)
		}
		under = fmt.Sprintf("%s, effect %d after %v, the page asked: %v", windowNameAt(to), effect.Load(), time.Since(start).Round(time.Millisecond), asked)
	}
	out = true
	testutil.DragMouseWatched(run, release, inW(150, 150), inW(150, 190), to)
	out = false
	select {
	case d := <-drops:
		t.Logf("the page got types %q, released over %s", d.Types, under)
		if len(d.Files) != 1 {
			t.Errorf("the page got %d files", len(d.Files))
			break
		}
		f := d.Files[0]
		got := make([]byte, len(f.Data))
		for i, b := range f.Data {
			got[i] = byte(b)
		}
		if f.Name != "image.png" || f.Type != MimePNG || f.Size != len(pngData) || !bytes.Equal(got, pngData) {
			t.Errorf("the page got %q, type %q, %d bytes; want image.png, %s, the %d bytes dragged", f.Name, f.Type, f.Size, MimePNG, len(pngData))
		}
	case <-time.After(20 * time.Second):
		sawMu.Lock()
		t.Errorf("the page got no drop (started %v, ended %+v, over %s), it saw %q", started, ended, under, saw)
		sawMu.Unlock()
	}
	run(time.Second)
	if ended == nil || ended.Action != DragCopy {
		t.Errorf("the drag ended %+v, want a copy", ended)
	}

	// The other way round: the page's picture into the window.
	mimes, dropped = nil, nil
	under = windowNameAt(page.at(100, 100))
	testutil.DragMouse(run, page.at(100, 100), page.at(140, 140), inW(150, 150))
	for end := time.Now().Add(10 * time.Second); dropped == nil && time.Now().Before(end); {
		run(200 * time.Millisecond)
	}
	switch {
	case dropped == nil:
		t.Errorf("no drop from the page, offered %q, dragged from %s", mimes, under)
	case !slices.Contains(mimes, MimePNG) || dropped.Mime != MimePNG:
		t.Errorf("offered %q, dropped as %q, want %s", mimes, dropped.Mime, MimePNG)
	default:
		cfg, err := png.DecodeConfig(bytes.NewReader(dropped.Data))
		if err != nil || cfg.Width != 40 || cfg.Height != 40 {
			t.Errorf("not the page's picture: %v by %v, %v", cfg.Width, cfg.Height, err)
		}
		t.Logf("the window got %d bytes, the file's own: %v", len(dropped.Data), bytes.Equal(dropped.Data, pngData))
	}

	// A file that the browser downloads only once it is dropped.
	take, mimes, dropped = MimeURIList, nil, nil
	testutil.DragMouse(run, page.at(300, 100), page.at(340, 140), inW(150, 150))
	for end := time.Now().Add(20 * time.Second); dropped == nil && time.Now().Before(end); {
		run(200 * time.Millisecond)
	}
	if dropped == nil {
		t.Fatalf("no drop of the page's file, offered %q", mimes)
	}
	paths := uriListPaths(string(dropped.Data))
	if len(paths) != 1 {
		t.Fatalf("the page's file was dropped as %q", dropped.Data)
	}
	// The browser leaves it, alone in a folder of its own.
	t.Cleanup(func() {
		os.Remove(paths[0])
		os.Remove(filepath.Dir(paths[0]))
	})
	if got, err := os.ReadFile(paths[0]); err != nil || filepath.Base(paths[0]) != "radui-test.png" || !bytes.Equal(got, pngData) {
		t.Errorf("the page's file came as %s, %d bytes, %v; want radui-test.png, %d bytes", paths[0], len(got), err, len(pngData))
	}
}
