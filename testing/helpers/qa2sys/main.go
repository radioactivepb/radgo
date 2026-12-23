// Command qa2sys is the RadLib helper of the smoke kit
// (testing/v0.2.1-smoke-tests.md; first written for the 0.2.0 kit, now in
// testing/archive/): sys/trash, sys/notify, sys/tray and
// sys/keyring on a real desktop, and a folder dialog on Windows. The 0.3
// Windows backends added sys/fswatch, sys/autostart, sys/idle, sys/power,
// sys/hotkey and sys/netmon (sys03.go), and the notify flags -app,
// -backend, -image, -urgency, -stay and -unregister; sys/screenshot
// added the screenshot command (screenshot.go).
//
// The runners copy this folder into radlib/ of the radgo checkout under test,
// build it into the work folder's bin and delete the copy at once. It uses
// only radlib's public API. Lines that start with "RESULT PASS", "RESULT
// FAIL" or "RESULT NOTRUN" are read by the runners; the rest is for people.
//
//	qa2sys trash PATH...
//	qa2sys notify [-icon FILE] [-timeout D] [-wait D] [-title T] [-app]
//	              [-backend auto|winrt|balloon] [-image] [-urgency low|critical]
//	              [-stay] [-unregister]
//	qa2sys notify-loop [-n 12] [-every 5s]
//	qa2sys tray [-wait D]
//	qa2sys keyring [-keep]
//	qa2sys keyring-leftovers [-since UNIX] [-delete-old] [-delete]
//	qa2sys folder            (Windows)
//	qa2sys fswatch [-r] [-poll D] [-wait D] PATH...
//	qa2sys autostart on|off|status|check
//	qa2sys idle [-wait D] [THRESHOLD]
//	qa2sys power [-wait D]
//	qa2sys power inhibit idle|sleep [-reason TEXT] [-wait D]
//	qa2sys hotkey [-wait D] KEYS
//	qa2sys netmon [-wait D]
//	qa2sys screenshot monitors|screen|area [--] X,Y,W,H|window [-id N]|pick|color [-request]
//	qa2sys install [-desktop] [-command NAME] [-keep]
//	qa2sys install status | make-bundle DIR   (make-bundle: macOS)
//	qa2sys uninstall
//	qa2sys elevate [-helper PATH] [-window] [-stay] whoami | sleep SECONDS
//	qa2sys FILE.qa2          (what a double-click on a .qa2 file runs)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/elevate"
	"git.radon.win/radon/radgo/radlib/sys/keyring"
	"git.radon.win/radon/radgo/radlib/sys/notify"
	"git.radon.win/radon/radgo/radlib/sys/trash"
	"git.radon.win/radon/radgo/radlib/sys/tray"
)

// The keyring item the keyring command writes and removes again.
const (
	krService = "radlib-qa2sys"
	krUser    = "josh"
	krSecret  = "pa55 wörd ✓"
)

// extra holds commands added by other files (folder_windows.go,
// sys03.go, install03.go): a new command is one entry, set in init.
var extra = map[string]func(args []string){}

// fallback, when set, gets a first argument that is no command (a file
// the system asked qa2sys to open); it reports whether it handled it.
var fallback func(cmd string, args []string) bool

func usage() {
	fmt.Println("usage: qa2sys trash PATH... | notify [flags] | notify-loop | tray [-wait D] | keyring [-keep] | keyring-leftovers | folder |")
	fmt.Println("       fswatch [-r] PATH... | autostart on|off|status|check | idle [THRESHOLD] | power [inhibit idle|sleep] | hotkey KEYS | netmon |")
	fmt.Println("       screenshot monitors|screen|area [--] X,Y,W,H|window [-id N]|pick|color [-request] |")
	fmt.Println("       nowplaying [-art FILE] [-window] [-no-runloop] [-wait D] |")
	fmt.Println("       install [-desktop] [-command NAME] [-keep] | install status | install make-bundle DIR | uninstall |")
	fmt.Println("       elevate [-helper PATH] [-window] [-stay] whoami | sleep SECONDS")
	os.Exit(2)
}

func result(v, format string, args ...any) {
	fmt.Printf("RESULT %s %s\n", v, fmt.Sprintf(format, args...))
}

func main() {
	// Before anything else, so nothing but elevateHelper runs with
	// administrator rights.
	if elevate.IsHelper(os.Args) {
		elevateHelper()
	}
	if notify.IsActivation(os.Args) {
		startedByClick()
		return
	}
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	switch cmd {
	case "trash":
		doTrash(args)
	case "notify":
		doNotify(args)
	case "notify-loop":
		doNotifyLoop(args)
	case "tray":
		doTray(args)
	case "keyring":
		doKeyring(args)
	case "keyring-leftovers":
		doKeyringLeftovers(args)
	default:
		if f := extra[cmd]; f != nil {
			f(args)
			return
		}
		if fallback != nil && fallback(cmd, args) {
			return
		}
		fmt.Println("unknown command", cmd)
		usage()
	}
}

// doTrash prints one line per path: "trashed:", "NO TRASH (item left in
// place):" or "ERROR:".
func doTrash(paths []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, p := range paths {
		err := trash.Move(ctx, p)
		switch {
		case err == nil:
			fmt.Println("trashed:", p)
		case errors.Is(err, trash.ErrNoTrash):
			fmt.Println("NO TRASH (item left in place):", p, err)
		default:
			fmt.Println("ERROR:", p, err)
		}
	}
}

// startedByClick runs when Windows started qa2sys for a click on a
// notification (notify -startonclick): it writes the click to
// %TEMP%\qa2sys-click.log.
func startedByClick() {
	line := fmt.Sprintf("%s started with %q", time.Now().Format("15:04:05"), os.Args[1:])
	n, err := notify.New(context.Background(), &notify.Options{AppName: "qa2sys", DesktopEntry: appID, StartOnClick: true})
	if err != nil {
		line += " New: " + err.Error()
	} else {
		select {
		case ev := <-n.Events():
			line += fmt.Sprintf(" event: %+v", ev)
		case <-time.After(30 * time.Second):
			line += " no event in 30 s"
		}
		n.Close()
	}
	f, err := os.OpenFile(filepath.Join(os.TempDir(), "qa2sys-click.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		fmt.Fprintln(f, line)
		f.Close()
	}
	fmt.Println(line)
}

func doNotify(args []string) {
	fs := flag.NewFlagSet("notify", flag.ExitOnError)
	icon := fs.String("icon", "", "icon file")
	timeout := fs.Duration("timeout", 60*time.Second, "notification timeout")
	wait := fs.Duration("wait", 90*time.Second, "how long to wait for events (0: do not wait)")
	title := fs.String("title", "qa2sys test", "title")
	body := fs.String("body", "Click the Open button, the body, or dismiss me.", "body text")
	app := fs.Bool("app", false, "set Options.DesktopEntry to "+appID+" (Windows: toasts)")
	backend := fs.String("backend", "", "auto (implies -app), winrt (implies -app) or balloon; empty: as before 0.3")
	withImage := fs.Bool("image", false, "attach a generated picture")
	urgency := fs.String("urgency", "normal", "low, normal or critical")
	stay := fs.Bool("stay", false, "keep waiting after a close event (clicks in Notification Center)")
	unreg := fs.Bool("unregister", false, "remove the "+appID+" toast registration and exit")
	startOnClick := fs.Bool("startonclick", false, "set Options.StartOnClick (implies -app); a click after qa2sys has ended is written to %TEMP%\\qa2sys-click.log")
	sendID := fs.String("id", "", "the notification's ID")
	fs.Parse(args)
	timeoutSet := false
	fs.Visit(func(f *flag.Flag) { timeoutSet = timeoutSet || f.Name == "timeout" })
	if *stay && !timeoutSet {
		// A positive Timeout is a toast's expiration time: keep it in
		// Notification Center for as long as -stay waits.
		*timeout = 0
	}
	if *unreg {
		if err := notify.Unregister(appID); err != nil {
			result("FAIL", "Unregister: %v", err)
			os.Exit(1)
		}
		result("PASS", "unregistered %s", appID)
		return
	}
	o := notify.Options{AppName: "qa2sys", StartOnClick: *startOnClick}
	*app = *app || *startOnClick
	switch *backend {
	case "":
	case "auto":
		*app = true
	case "winrt":
		*app = true
		o.Backend = notify.WinRT
	case "balloon":
		o.Backend = notify.Balloon
	default:
		fmt.Println("unknown backend", *backend)
		os.Exit(2)
	}
	if *app {
		o.DesktopEntry = appID
	}
	urg := notify.Normal
	switch *urgency {
	case "low":
		urg = notify.Low
	case "critical":
		urg = notify.Critical
	}
	var img image.Image
	if *withImage {
		img = testPicture()
	}
	ctx := context.Background()
	n, err := notify.New(ctx, &o)
	if err != nil {
		fmt.Println("notify.New:", err)
		if errors.Is(err, notify.ErrUnavailable) {
			result("NOTRUN", "no notification service: %v", err)
		} else {
			result("FAIL", "notify.New: %v", err)
		}
		os.Exit(1)
	}
	defer n.Close()
	fmt.Println("backend:", n.Backend())
	id, err := n.Send(ctx, notify.Notification{
		ID:      *sendID,
		Title:   *title,
		Body:    *body,
		Icon:    *icon,
		Image:   img,
		Actions: []notify.Action{{ID: notify.DefaultAction}, {ID: "open", Label: "Open"}},
		Urgency: urg,
		Timeout: *timeout,
	})
	if err != nil {
		fmt.Println("Send:", err)
		result("FAIL", "Send: %v", err)
		os.Exit(1)
	}
	fmt.Println("sent, id", id)
	if *wait <= 0 {
		result("PASS", "sent with no error (backend %s)", n.Backend())
		return
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	end := time.After(*wait)
	for {
		select {
		case ev, ok := <-n.Events():
			if !ok {
				result("PASS", "sent; event channel closed")
				return
			}
			fmt.Printf("%s event: %+v\n", time.Now().Format("15:04:05"), ev)
			if ev.Closed && !*stay {
				result("PASS", "sent; closed with reason %d", ev.Reason)
				return
			}
			if ev.Action != "" {
				// The server usually closes it right after an action;
				// show that too, but do not wait for it long.
				end = time.After(2 * time.Second)
			}
		case <-end:
			result("PASS", "sent; no close event within %v", *wait)
			return
		case <-sig:
			result("PASS", "sent; stopped by Ctrl+C")
			return
		}
	}
}

// doNotifyLoop sends one notification every few seconds, for restarting the
// notification daemon meanwhile. PASS when nothing hangs and the last three
// sends worked again.
func doNotifyLoop(args []string) {
	fs := flag.NewFlagSet("notify-loop", flag.ExitOnError)
	count := fs.Int("n", 12, "number of sends")
	every := fs.Duration("every", 5*time.Second, "pause between sends")
	fs.Parse(args)
	ctx := context.Background()
	n, err := notify.New(ctx, &notify.Options{AppName: "qa2sys"})
	if err != nil {
		fmt.Println("notify.New:", err)
		result("FAIL", "notify.New: %v", err)
		os.Exit(1)
	}
	defer n.Close()
	var errs []error
	for i := 1; i <= *count; i++ {
		sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		id, err := n.Send(sctx, notify.Notification{Title: fmt.Sprint("qa2sys loop ", i), Body: "restart the notification daemon now", Timeout: 4 * time.Second})
		cancel()
		fmt.Println(time.Now().Format("15:04:05"), "send", i, "id", id, "err", err)
		errs = append(errs, err)
		if i < *count {
			time.Sleep(*every)
		}
	}
	nerr := 0
	for _, e := range errs {
		if e != nil {
			nerr++
		}
	}
	tail := errs
	if len(tail) > 3 {
		tail = tail[len(tail)-3:]
	}
	for _, e := range tail {
		if e != nil {
			result("FAIL", "%d of %d sends failed, and the last sends still fail: %v", nerr, len(errs), e)
			os.Exit(1)
		}
	}
	result("PASS", "%d of %d sends failed during the restart; the last %d worked", nerr, len(errs), len(tail))
}

func doTray(args []string) {
	fs := flag.NewFlagSet("tray", flag.ExitOnError)
	wait := fs.Duration("wait", 5*time.Minute, "give up after this long")
	fs.Parse(args)
	ctx := context.Background()
	quit := make(chan struct{})
	t, err := tray.New(ctx, &tray.Options{
		ID: "win.radon.qa2sys", Title: "qa2sys", Icon: "applications-internet", Tooltip: "qa2sys tray test",
		OnActivate: func() { fmt.Println("activate (left click)") },
		Menu: []*tray.MenuItem{
			{Label: "_Hello", OnClick: func() { fmt.Println("Hello clicked") }},
			{Label: "Check me", Check: tray.Checkbox, OnToggle: func(on bool) { fmt.Println("checked:", on) }},
			{Separator: true},
			{Label: "_Quit", OnClick: func() { fmt.Println("Quit clicked"); close(quit) }},
		},
	})
	if errors.Is(err, tray.ErrUnavailable) {
		fmt.Println("no system tray available:", err)
		result("NOTRUN", "no system tray: %v", err)
		return
	}
	if err != nil {
		fmt.Println("tray.New:", err)
		result("FAIL", "tray.New: %v", err)
		os.Exit(1)
	}
	defer t.Close()
	fmt.Println("tray icon is up; choose Quit in its menu or press Ctrl+C")
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	select {
	case <-quit:
		result("PASS", "Quit chosen in the tray menu")
	case <-sig:
		result("FAIL", "stopped by Ctrl+C before Quit was chosen")
	case <-time.After(*wait):
		result("FAIL", "Quit was not chosen within %v", *wait)
	}
}

// testPicture is a 128×128 picture for notify -image: four coloured
// squares.
func testPicture() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	cols := []color.NRGBA{{0xd0, 0x30, 0x30, 0xff}, {0x30, 0xa0, 0x30, 0xff}, {0x30, 0x50, 0xd0, 0xff}, {0xe0, 0xc0, 0x20, 0xff}}
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			img.SetNRGBA(x, y, cols[x/64+2*(y/64)])
		}
	}
	return img
}

// keyringBackend names the keyring the system uses, for the smoke list.
func keyringBackend() string {
	switch runtime.GOOS {
	case "windows":
		return "wincred"
	case "darwin":
		return "keychain"
	}
	return "secret-service"
}

func doKeyring(args []string) {
	fs := flag.NewFlagSet("keyring", flag.ExitOnError)
	keep := fs.Bool("keep", false, "leave the item in place (remove it with keyring-leftovers -delete)")
	fs.Parse(args)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	kr, err := keyring.Open(ctx, nil)
	if err != nil {
		fmt.Println("keyring.Open:", err, "(unavailable:", errors.Is(err, keyring.ErrUnavailable), ")")
		if errors.Is(err, keyring.ErrUnavailable) {
			result("NOTRUN", "no keyring: %v", err)
		} else {
			result("FAIL", "keyring.Open: %v", err)
		}
		os.Exit(1)
	}
	defer kr.Close()
	fmt.Println("backend:", keyringBackend())
	fmt.Println("encrypted session:", kr.Encrypted())
	check := func(what string, err error) {
		if err != nil {
			fmt.Println("FAIL", what, err)
			// Never leave the item behind, whatever failed.
			kr.DeletePassword(context.Background(), krService, krUser)
			result("FAIL", "%s: %v", what, err)
			os.Exit(1)
		}
		fmt.Println("ok  ", what)
	}
	check("SetPassword", kr.SetPassword(ctx, krService, krUser, krSecret))
	pw, err := kr.GetPassword(ctx, krService, krUser)
	check("GetPassword", err)
	if pw != krSecret {
		check("read back", fmt.Errorf("read back %q, want %q", pw, krSecret))
	}
	items, err := kr.Search(ctx, map[string]string{"service": krService})
	check("Search", err)
	if len(items) != 1 || items[0].Attributes["username"] != krUser {
		check("Search result", fmt.Errorf("found %d items: %+v", len(items), items))
	}
	if *keep {
		result("PASS", "SetPassword, GetPassword, Search; item %s:%s kept (remove it with keyring-leftovers -delete)", krService, krUser)
		return
	}
	check("DeletePassword", kr.DeletePassword(ctx, krService, krUser))
	_, err = kr.GetPassword(ctx, krService, krUser)
	if err == nil {
		check("after delete", errors.New("item still there after delete"))
	}
	fmt.Println("ok   after delete GetPassword says:", err)
	if !errors.Is(err, keyring.ErrNotFound) {
		result("FAIL", "after delete GetPassword gave %v, want ErrNotFound", err)
		os.Exit(1)
	}
	result("PASS", "SetPassword, GetPassword (non-ASCII secret), Search, DeletePassword; nothing left")
}

// doKeyringLeftovers lists items that a smoke run could have left behind:
// this helper's own item and the items of the keyring tests (TestLive and
// TestKeychain name their services radlib-test-... and radlib-keyring-test-...).
// With -since UNIX (seconds), test items made before that moment are old
// leftovers from an earlier run: they are listed as "old:" and do not fail
// the check. -delete-old removes those old items.
func doKeyringLeftovers(args []string) {
	fs := flag.NewFlagSet("keyring-leftovers", flag.ExitOnError)
	since := fs.Int64("since", 0, "unix seconds: test items made before this are old leftovers")
	delOld := fs.Bool("delete-old", false, "remove the old leftovers")
	delAll := fs.Bool("delete", false, "remove every leftover found (after keyring -keep)")
	fs.Parse(args)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	kr, err := keyring.Open(ctx, nil)
	if err != nil {
		fmt.Println("keyring.Open:", err)
		result("NOTRUN", "keyring.Open: %v", err)
		return
	}
	defer kr.Close()
	items, err := kr.Search(ctx, nil)
	if err != nil {
		fmt.Println("Search:", err)
		result("NOTRUN", "listing all items failed: %v", err)
		return
	}
	n, old := 0, 0
	oldSvcs := map[string]bool{}
	for _, it := range items {
		svc := it.Attributes["service"]
		if svc != krService && !strings.HasPrefix(svc, "radlib-test-") && !strings.HasPrefix(svc, "radlib-keyring-test-") {
			continue
		}
		made := itemMade(it, svc)
		if *since > 0 && !made.IsZero() && made.Unix() < *since {
			fmt.Printf("old: service=%q label=%q made %s\n", svc, it.Label, made.Local().Format("2006-01-02 15:04"))
			old++
			oldSvcs[svc] = true
			continue
		}
		fmt.Printf("leftover: service=%q label=%q\n", svc, it.Label)
		if *delAll {
			oldSvcs[svc] = true
			continue
		}
		n++
	}
	if *delOld || *delAll {
		for svc := range oldSvcs {
			if _, err := kr.Delete(ctx, map[string]string{"service": svc}); err != nil {
				fmt.Printf("delete %q: %v\n", svc, err)
				n++
			} else {
				fmt.Printf("deleted: service=%q\n", svc)
			}
		}
	}
	oldNote := ""
	if old > 0 {
		oldNote = fmt.Sprintf("; %d old test item(s) from an earlier run (not this one)", old)
		if *delOld {
			oldNote += ", removed"
		}
	}
	if n > 0 {
		result("FAIL", "%d test item(s) left in the keyring (listed above)%s", n, oldNote)
		return
	}
	result("PASS", "no test items left by this run among %d keyring items%s", len(items), oldNote)
}

// itemMade is when a keyring item was made: its Created time, or else
// the UnixNano stamp TestLive puts at the end of its service name.
func itemMade(it keyring.Item, svc string) time.Time {
	if !it.Created.IsZero() {
		return it.Created
	}
	if i := strings.LastIndexByte(svc, '-'); i >= 0 {
		if ns, err := strconv.ParseInt(svc[i+1:], 10, 64); err == nil && ns > 1e18 {
			return time.Unix(0, ns)
		}
	}
	return time.Time{}
}
