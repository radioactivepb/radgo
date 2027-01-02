// Command davcheck checks net/webdav, caldav and carddav against a real
// server for the 0.3 smoke kit (radgo #17, items DV1 to DV6). It creates
// and removes only items it names itself (a folder, event or contact
// called "radgo-davcheck-..." or "radgo davcheck ...") and never changes
// anything else.
//
//	go run ./radlib/net/webdav/internal/davcheck [-user NAME] MODE URL-OR-EMAIL
//
// MODE is one of:
//
//	webdav   URL       make a scratch folder, write, read, lock, move and delete in it (DV1)
//	fs       URL       list the tree read-only and print a file's SHA-256 (DV2)
//	caldav   URL|email list calendars, then add, sync and delete one test event (DV3, DV4, DV6)
//	carddav  URL|email list address books, then add, sync and delete one test contact (DV5)
//
// The password is asked for without echo (or read from DAVCHECK_PASS).
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/ics"
	"git.radon.win/radon/radgo/radlib/encoding/vcard"
	"git.radon.win/radon/radgo/radlib/net/webdav"
	"git.radon.win/radon/radgo/radlib/net/webdav/caldav"
	"git.radon.win/radon/radgo/radlib/net/webdav/carddav"
	"git.radon.win/radon/radgo/radlib/sys/term"
)

var (
	in     = bufio.NewReader(os.Stdin)
	failed = 0
)

func main() {
	user := flag.String("user", "", "user name (default: the email address, or asked)")
	insecure := flag.Bool("insecure", false, "allow the password over plain http to a host other than loopback")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: davcheck [-user NAME] webdav|fs|caldav|carddav URL-OR-EMAIL")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 2 {
		flag.Usage()
		os.Exit(2)
	}
	mode, target := flag.Arg(0), flag.Arg(1)
	if *user == "" && strings.Contains(target, "@") && !strings.Contains(target, "://") {
		*user = target
	}
	if *user == "" {
		*user = ask("User name: ")
	}
	opt := &webdav.Options{Username: *user, Password: password(), AllowInsecureAuth: *insecure,
		Header: map[string][]string{"User-Agent": {"radgo-davcheck"}}}
	ctx := context.Background()
	switch mode {
	case "webdav":
		checkWebDAV(ctx, target, opt)
	case "fs":
		checkFS(target, opt)
	case "caldav":
		checkCalDAV(ctx, target, opt)
	case "carddav":
		checkCardDAV(ctx, target, opt)
	default:
		flag.Usage()
		os.Exit(2)
	}
	if failed > 0 {
		fmt.Printf("\n%d check(s) FAILED\n", failed)
		os.Exit(1)
	}
	fmt.Println("\nall checks PASS")
}

func password() string {
	if p := os.Getenv("DAVCHECK_PASS"); p != "" {
		return p
	}
	fmt.Print("Password (not shown): ")
	if term.IsTerminal(os.Stdin) {
		b, err := term.ReadPassword(os.Stdin)
		fmt.Println()
		if err != nil {
			// Never fall back to an echoed read on a terminal.
			fmt.Fprintln(os.Stderr, "davcheck: reading the password:", err)
			os.Exit(2)
		}
		return string(b)
	}
	return strings.TrimRight(readLine(), "\r\n")
}

func readLine() string {
	s, _ := in.ReadString('\n')
	return s
}

func ask(prompt string) string {
	fmt.Print(prompt)
	return strings.TrimSpace(readLine())
}

func check(name string, err error) bool {
	if err != nil {
		failed++
		fmt.Printf("FAIL  %s: %v\n", name, err)
		return false
	}
	fmt.Printf("PASS  %s\n", name)
	return true
}

func expect(name string, err, want error) bool {
	if errors.Is(err, want) {
		return check(name, nil)
	}
	if err == nil {
		err = errors.New("succeeded")
	}
	return check(name, fmt.Errorf("want %v, got %w", want, err))
}

func stamp() string { return time.Now().Format("20060102-150405") }

func randomID() string {
	var b [6]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// checkWebDAV is DV1. Everything happens inside a new scratch folder.
func checkWebDAV(ctx context.Context, url string, opt *webdav.Options) {
	c, err := webdav.New(url, opt)
	if !check("connect", err) {
		return
	}
	list, err := c.List(ctx, "")
	if !check(fmt.Sprintf("list (%d entries)", len(list)), err) {
		return
	}
	dir := "radgo-davcheck-" + stamp() + "/"
	if !check("mkdir "+dir, c.Mkdir(ctx, dir)) {
		return
	}
	defer func() {
		check("delete "+dir, c.Delete(ctx, dir, nil))
		_, err := c.Stat(ctx, dir)
		expect(dir+" is gone", err, webdav.ErrNotFound)
	}()
	file := dir + "radgo-davcheck.txt"
	data := "radgo davcheck " + time.Now().Format(time.RFC3339) + "\n"
	etag, err := c.Put(ctx, file, strings.NewReader(data), &webdav.PutOptions{ContentType: "text/plain", Cond: webdav.Conditions{MustNotExist: true}})
	check("put "+file, err)
	rc, res, err := c.Get(ctx, file)
	if check("get", err) {
		b, _ := io.ReadAll(rc)
		rc.Close()
		if string(b) != data {
			check("get returns what was put", fmt.Errorf("got %q", b))
		}
		if etag == "" {
			etag = res.ETag
		}
	}
	_, err = c.Put(ctx, file, strings.NewReader("stale"), &webdav.PutOptions{Cond: webdav.Conditions{IfMatch: `"radgo-davcheck-stale"`}})
	expect("conditional put refused (412)", err, webdav.ErrPreconditionFailed)
	l, err := c.Lock(ctx, file, &webdav.LockOptions{Owner: "radgo davcheck", Timeout: time.Minute})
	if check("lock", err) {
		_, err = c.Put(ctx, file, strings.NewReader("no token"), nil)
		expect("put without the lock token refused (423)", err, webdav.ErrLocked)
		_, err = c.Put(ctx, file, strings.NewReader(data), &webdav.PutOptions{Cond: webdav.Conditions{LockToken: l.Token}})
		check("put with the lock token", err)
		check("unlock", c.Unlock(ctx, l))
	}
	check("move", c.Move(ctx, file, dir+"radgo-davcheck-moved.txt", &webdav.CopyOptions{NoOverwrite: true}))
	if used, avail, err := c.Quota(ctx, ""); err == nil {
		fmt.Printf("info  quota: used %d, available %d bytes (-1: not reported)\n", used, avail)
	}
}

// checkFS is DV2: read-only.
func checkFS(url string, opt *webdav.Options) {
	c, err := webdav.New(url, opt)
	if !check("connect", err) {
		return
	}
	fsys := c.FS("")
	defer fsys.Close()
	n := 0
	err = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.Count(p, "/") >= 2 && d.IsDir() {
			return fs.SkipDir
		}
		if n++; n > 200 {
			return fs.SkipAll
		}
		if d.IsDir() {
			fmt.Println("  " + p + "/")
		} else if info, err := d.Info(); err == nil {
			fmt.Printf("  %s  (%d bytes)\n", p, info.Size())
		}
		return nil
	})
	if !check("walk the tree (2 levels, 200 entries at most)", err) {
		return
	}
	name := ask("Type a file path from the list to hash (empty to skip): ")
	if name == "" {
		return
	}
	f, err := fsys.Open(name)
	if !check("open "+name, err) {
		return
	}
	defer f.Close()
	h := sha256.New()
	nb, err := io.Copy(h, f)
	if check(fmt.Sprintf("read %d bytes", nb), err) {
		fmt.Printf("SHA-256  %x  %s\n", h.Sum(nil), name)
		fmt.Println("Compare with: shasum -a 256 FILE (Mac, Linux) or Get-FileHash FILE (Windows)")
	}
}

func pick(prompt string, n int) int {
	for {
		s := ask(prompt)
		i, err := strconv.Atoi(s)
		if err == nil && i >= 1 && i <= n {
			return i - 1
		}
		if s == "" {
			return -1
		}
	}
}

// checkCalDAV is DV3 and DV4 (and DV6 against a second provider).
func checkCalDAV(ctx context.Context, target string, opt *webdav.Options) {
	c, err := caldav.Discover(ctx, target, opt, nil)
	if !check("discover", err) {
		return
	}
	fmt.Println("info  endpoint", c.WebDAV().Endpoint().Redacted())
	homes, err := c.HomeSet(ctx)
	if !check(fmt.Sprintf("calendar home set %v", homes), err) {
		return
	}
	var cals []*caldav.Calendar
	for _, h := range homes {
		cs, err := c.Calendars(ctx, h)
		check("list calendars in "+h, err)
		cals = append(cals, cs...)
	}
	for i, k := range cals {
		ro := ""
		if k.ReadOnly {
			ro = " (read-only)"
		}
		fmt.Printf("  %d. %s  %v%s  %s\n", i+1, k.Name, k.Components, ro, k.Path)
	}
	fmt.Println("Gut check: these are the calendars your calendar app shows.")
	i := pick("Pick a writable calendar for the test event (number, empty to stop): ", len(cals))
	if i < 0 {
		return
	}
	cal := cals[i]
	token, err := syncToken(ctx, c.WebDAV(), cal.Path)
	syncOK := err == nil
	if !syncOK {
		fmt.Println("info  sync-collection:", err)
	}
	now := time.Now()
	uid := "radgo-davcheck-" + randomID()
	title := "radgo davcheck " + now.Format("15:04")
	vc := ics.New("-//radgo//davcheck//EN")
	ev := &ics.Component{Name: "VEVENT"}
	ev.AddText("UID", uid)
	ev.Add(ics.TimeProperty("DTSTAMP", ics.Time{Time: now.UTC()}))
	ev.Add(ics.TimeProperty("DTSTART", ics.Time{Time: now.Add(time.Hour).Truncate(time.Minute).UTC()}))
	ev.Add(ics.TimeProperty("DTEND", ics.Time{Time: now.Add(90 * time.Minute).Truncate(time.Minute).UTC()}))
	ev.AddText("SUMMARY", title)
	vc.AddComponent(ev)
	path := cal.Path + uid + ".ics"
	_, err = c.Put(ctx, path, vc, &webdav.Conditions{MustNotExist: true})
	if !check("add event "+strconv.Quote(title)+" in an hour", err) {
		return
	}
	etag := ""
	defer func() {
		ask("Press Enter to delete the test event: ")
		check("delete the test event", c.Delete(ctx, path, &webdav.Conditions{IfMatch: etag}))
		_, err := c.Get(ctx, path)
		expect("test event is gone", err, webdav.ErrNotFound)
		fmt.Println("Check: the event is gone from your phone within a minute.")
	}()
	fmt.Println("Check: the event shows on your phone within a minute. Edit its title there.")
	ask("Press Enter after you changed the title on the phone: ")
	o, err := c.Get(ctx, path)
	if check("read the event back", err) {
		etag = o.ETag
		fmt.Printf("info  title now: %q\n", o.Data.Sub("VEVENT").Get("SUMMARY").Text())
	}
	if syncOK {
		res, err := c.Sync(ctx, cal.Path, token)
		if check("sync since before the event was added", err) {
			for _, x := range res.Changed {
				if x.Path == path && x.Data != nil {
					fmt.Printf("info  sync sees: %q\n", x.Data.Sub("VEVENT").Get("SUMMARY").Text())
				}
			}
		}
	}
}

// checkCardDAV is DV5.
func checkCardDAV(ctx context.Context, target string, opt *webdav.Options) {
	c, err := carddav.Discover(ctx, target, opt, nil)
	if !check("discover", err) {
		return
	}
	fmt.Println("info  endpoint", c.WebDAV().Endpoint().Redacted())
	homes, err := c.HomeSet(ctx)
	if !check(fmt.Sprintf("address book home set %v", homes), err) {
		return
	}
	var books []*carddav.AddressBook
	for _, h := range homes {
		bs, err := c.AddressBooks(ctx, h)
		check("list address books in "+h, err)
		books = append(books, bs...)
	}
	for i, b := range books {
		ro := ""
		if b.ReadOnly {
			ro = " (read-only)"
		}
		fmt.Printf("  %d. %s  vCard %v%s  %s\n", i+1, b.Name, b.Versions, ro, b.Path)
	}
	fmt.Println("Gut check: these are the address books your contacts app shows.")
	i := pick("Pick a writable address book for the test contact (number, empty to stop): ", len(books))
	if i < 0 {
		return
	}
	book := books[i]
	token, err := syncToken(ctx, c.WebDAV(), book.Path)
	syncOK := err == nil
	if !syncOK {
		fmt.Println("info  sync-collection:", err)
	}
	uid := "radgo-davcheck-" + randomID()
	card := vcard.New("3.0")
	card.AddText("UID", uid)
	card.AddText("FN", "radgo davcheck")
	card.Add(&vcard.Property{Name: "N", Value: "davcheck;radgo;;;"})
	card.AddText("NOTE", "Test contact made by radgo davcheck "+time.Now().Format(time.RFC3339)+"; it deletes it.")
	path := book.Path + uid + ".vcf"
	_, err = c.Put(ctx, path, card, &webdav.Conditions{MustNotExist: true})
	if !check(`add contact "radgo davcheck"`, err) {
		return
	}
	etag := ""
	defer func() {
		ask("Press Enter to delete the test contact: ")
		check("delete the test contact", c.Delete(ctx, path, &webdav.Conditions{IfMatch: etag}))
		_, err := c.Get(ctx, path)
		expect("test contact is gone", err, webdav.ErrNotFound)
		fmt.Println("Check: the contact is gone from your phone within a minute.")
	}()
	fmt.Println("Check: the contact shows on your phone within a minute. Edit its name there.")
	ask("Press Enter after you changed the name on the phone: ")
	o, err := c.Get(ctx, path)
	if check("read the contact back", err) {
		etag = o.ETag
		fmt.Printf("info  name now: %q\n", o.Card.FormattedName())
	}
	if syncOK {
		res, err := c.Sync(ctx, book.Path, token)
		if check("sync since before the contact was added", err) {
			for _, x := range res.Changed {
				if x.Path == path && x.Card != nil {
					fmt.Printf("info  sync sees: %q\n", x.Card.FormattedName())
				}
			}
		}
	}
}

// syncToken returns the current sync token of a collection, reading only
// ETags (not the data of every object, which a big calendar has a lot
// of).
func syncToken(ctx context.Context, dav *webdav.Client, coll string) (string, error) {
	tok := ""
	for i := 0; i < 1000; i++ {
		r, err := dav.Sync(ctx, coll, tok, nil)
		if err != nil {
			return "", err
		}
		tok = r.Token
		if !r.Truncated {
			return tok, nil
		}
	}
	return "", errors.New("sync answer stays truncated")
}
