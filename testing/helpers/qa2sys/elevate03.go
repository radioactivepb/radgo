package main

// Subcommands for sys/elevate (radgo #21): qa2sys starts itself as the
// elevated helper through the system's own prompt (pkexec on Linux, UAC
// on Windows).

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/elevate"
)

func init() { extra["elevate"] = doElevate }

// maxSleep is the longest elevate sleep, in seconds.
const maxSleep = 600

type whoami struct {
	UID      int    // -1 on Windows
	Elevated bool   // as the helper sees itself
	PID      int    // the helper's
	Caller   string // who asked, as the system reports it
}

// elevateHelper is the elevated side. main calls it before anything
// else.
func elevateHelper() {
	// The helper shares the terminal of the program that started it.
	// Ctrl+C there, or closing it, must end the caller only: the smoke
	// step checks that the helper then ends by itself.
	signal.Ignore(os.Interrupt, syscall.SIGHUP)
	err := elevate.Serve(context.Background(), &elevate.Server{Commands: map[string]elevate.Handler{
		"whoami": func(_ context.Context, r *elevate.Request) (any, error) {
			w := whoami{UID: os.Geteuid(), Elevated: elevate.IsElevated(), PID: os.Getpid(), Caller: "unknown"}
			if c := r.Caller(); c.SID != "" {
				w.Caller = c.SID
			} else if c.UID >= 0 {
				w.Caller = "uid " + strconv.Itoa(c.UID)
			}
			return w, nil
		},
		// sleep does not look at its context, as a handler stuck in a
		// system call would not: Serve has to end the process.
		"sleep": func(_ context.Context, r *elevate.Request) (any, error) {
			var n int
			if err := r.Decode(&n); err != nil {
				return nil, err
			}
			if n < 1 || n > maxSleep {
				return nil, fmt.Errorf("sleep must be 1 to %d", maxSleep)
			}
			r.Progress(0, int64(n))
			time.Sleep(time.Duration(n) * time.Second)
			return nil, nil
		},
	}})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func elevateUsage() {
	fmt.Println("usage: qa2sys elevate [-helper PATH] [-window] [-stay] whoami | sleep SECONDS")
	os.Exit(2)
}

func doElevate(args []string) {
	fs := flag.NewFlagSet("elevate", flag.ExitOnError)
	helper := fs.String("helper", "", "absolute path of the qa2sys to run as the helper (default: this one)")
	window := fs.Bool("window", false, "Windows: the window in front (the console) owns the UAC dialog")
	stay := fs.Bool("stay", false, "after whoami, keep the helper until it ends by itself (idle, 2 minutes)")
	// The command may come before or after the flags.
	cmd := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	secs := 0
	if cmd == "sleep" && len(args) > 0 {
		secs, _ = strconv.Atoi(args[0])
		args = args[1:]
	}
	fs.Parse(args)
	if rest := fs.Args(); cmd == "" && len(rest) > 0 {
		cmd = rest[0]
		if cmd == "sleep" && len(rest) > 1 {
			secs, _ = strconv.Atoi(rest[1])
		}
	}
	if cmd != "whoami" && cmd != "sleep" || cmd == "sleep" && (secs < 1 || secs > maxSleep) {
		elevateUsage()
	}
	opt := &elevate.Options{Path: *helper}
	if *window {
		opt.Window = frontWindow()
	}

	fmt.Println("asking for administrator rights; answer the system's dialog")
	ctx := context.Background()
	h, err := elevate.Start(ctx, opt)
	switch {
	case errors.Is(err, elevate.ErrInsecurePath):
		fmt.Println("refused:", strings.TrimPrefix(err.Error(), "elevate: "))
		result("NOTRUN", "elevate %s: refused before any prompt", cmd)
		return
	case errors.Is(err, elevate.ErrCancelled):
		fmt.Println("canceled")
		result("NOTRUN", "elevate %s: canceled in the dialog", cmd)
		return
	case errors.Is(err, elevate.ErrDenied):
		fmt.Println("denied:", err)
		result("NOTRUN", "elevate %s: denied", cmd)
		return
	case errors.Is(err, elevate.ErrUnsupported):
		fmt.Println("not supported on this system:", err)
		result("NOTRUN", "elevate %s: not supported on this system", cmd)
		return
	case err != nil:
		result("FAIL", "elevate %s: %v", cmd, err)
		os.Exit(1)
	}
	if cmd == "sleep" {
		err = h.Call(ctx, "sleep", secs, nil, func(int64, int64) {
			fmt.Printf("waiting: the helper (process %d) sleeps %d s; end qa2sys now, as the step says\n", h.PID(), secs)
		})
	} else {
		err = elevateWhoami(ctx, h, *stay)
	}
	if cerr := h.Close(); err == nil && cerr != nil {
		err = cerr
	}
	if err != nil {
		result("FAIL", "elevate %s: %v", cmd, err)
		os.Exit(1)
	}
	result("PASS", "elevate %s", cmd)
}

func elevateWhoami(ctx context.Context, h *elevate.Helper, stay bool) error {
	var w whoami
	if err := h.Call(ctx, "whoami", nil, &w, nil); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		fmt.Println("uid", w.UID)
	}
	fmt.Println("elevated:", yesNo(w.Elevated))
	fmt.Println("helper process:", w.PID)
	fmt.Println("asked by:", w.Caller)
	if !w.Elevated {
		return errors.New("the helper is not elevated")
	}
	if !stay {
		return nil
	}
	const wait = elevate.DefaultIdleTimeout + 10*time.Second
	fmt.Printf("waiting %v without a call; the helper should end by itself\n", wait)
	time.Sleep(wait)
	if err := h.Call(ctx, "whoami", nil, &w, nil); !errors.Is(err, elevate.ErrClosed) {
		return fmt.Errorf("the helper is still there after %v without a call (%v)", wait, err)
	}
	fmt.Println("the helper has ended")
	return nil
}
