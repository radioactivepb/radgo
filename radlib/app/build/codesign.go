package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/encoding/plist"
)

// CodeSignOptions configure [CodeSign].
type CodeSignOptions struct {
	// Identity names the certificate in the keychain, as
	// "Developer ID Application: Name (TEAMID)" or its SHA-1. "-" signs
	// ad hoc, which needs no certificate and cannot be notarized.
	// Required.
	Identity string
	// Entitlements is a property list of entitlements for the hardened
	// runtime, relative to the project root. Empty means none.
	Entitlements string
	// Inherit names further programs in Contents/MacOS, separated by spaces,
	// that the app itself starts, if the app is in Apple's App Sandbox (its
	// Entitlements have com.apple.security.app-sandbox). They run in the
	// app's sandbox, and for that macOS wants them signed with
	// com.apple.security.app-sandbox and com.apple.security.inherit and with
	// nothing else: signed as the app is, they would be ended at once. Their
	// identifier becomes the app's, a dot and their name. An example is
	// gpuhelper, which package radui/gfx/gpu needs in the sandbox. A name
	// that isn't there is an error, and so is an app without a sandbox, since
	// they couldn't start there.
	//
	// An .app that is up to date isn't signed again: after a change here or
	// in Entitlements, run the build with -f once.
	//
	// It is one string, not a list, so that two CodeSignOptions can still be
	// compared with ==, which a program built with 1.0 may do.
	//
	// Experimental: new in 1.4.
	Inherit string
	// Keychain is the keychain holding the certificate. Empty means the
	// usual search list.
	Keychain string
	// NotaryProfile, when not empty, sends the signed bundle to Apple's
	// notary service and staples the ticket to it. It names credentials
	// stored in the keychain beforehand with
	// "xcrun notarytool store-credentials"; no password passes through
	// the build. It needs a Developer ID identity.
	NotaryProfile string
}

// CodeSign returns a MacAppOptions.Sign function that signs a bundle
// with Apple's codesign, with the hardened runtime and a secure
// timestamp, and with NotaryProfile notarizes and staples it. It runs on
// macOS with Xcode's command line tools. It panics if opt or
// opt.Identity is empty, or if NotaryProfile is set for an ad-hoc
// identity.
//
//	MacApp: build.MacAppOptions{Sign: build.CodeSign(&build.CodeSignOptions{
//		Identity:      os.Getenv("MAC_SIGN_IDENTITY"),
//		NotaryProfile: "notary",
//	})},
func CodeSign(opt *CodeSignOptions) func(ctx context.Context, r *Run, bundle string) error {
	if opt == nil || opt.Identity == "" {
		panic("build: CodeSign needs CodeSignOptions.Identity")
	}
	o := *opt
	inherit := strings.Fields(o.Inherit)
	if o.Identity == "-" && o.NotaryProfile != "" {
		panic("build: CodeSign: an ad-hoc signature cannot be notarized")
	}
	return func(ctx context.Context, r *Run, bundle string) error {
		if runtime.GOOS != "darwin" {
			return errors.New("codesign: signing a .app needs a Mac")
		}
		args := []string{"--force", "--options", "runtime"}
		if o.Identity != "-" {
			args = append(args, "--timestamp")
		}
		args = append(args, "--sign", o.Identity)
		if o.Keychain != "" {
			args = append(args, "--keychain", r.Path(o.Keychain))
		}
		own := args[:len(args):len(args)]
		if o.Entitlements != "" {
			own = append(own, "--entitlements", r.Path(o.Entitlements))
		}
		// Inside out: further programs first. The bundle comes last, which
		// signs the main program and seals the rest; codesign refuses to
		// sign the main program while another one is unsigned.
		id, others, err := otherPrograms(bundle)
		if err != nil {
			return err
		}
		heirs := args[:len(args):len(args)]
		if len(inherit) > 0 {
			if err := checkInherit(inherit, others, o.Entitlements, r.Path(o.Entitlements)); err != nil {
				return err
			}
			dir, err := os.MkdirTemp("", "codesign-*")
			if err != nil {
				return err
			}
			defer os.RemoveAll(dir)
			file := filepath.Join(dir, "inherit.plist")
			if err := os.WriteFile(file, []byte(inheritPlist), 0o600); err != nil {
				return err
			}
			heirs = append(heirs, "--entitlements", file)
		}
		for _, path := range others {
			with := own
			if name := filepath.Base(path); slices.Contains(inherit, name) {
				with = append(heirs[:len(heirs):len(heirs)], "--identifier", id+"."+name)
			}
			if err := r.Exec(ctx, "codesign", append(with[:len(with):len(with)], path)...); err != nil {
				return err
			}
		}
		if err := r.Exec(ctx, "codesign", append(own, bundle)...); err != nil {
			return err
		}
		if err := r.Exec(ctx, "codesign", "--verify", "--strict", "--deep", bundle); err != nil {
			return err
		}
		if o.NotaryProfile == "" {
			return nil
		}
		return notarize(ctx, r, o.NotaryProfile, bundle)
	}
}

// The two entitlements of a program that runs in the sandbox of the one that
// started it.
const (
	sandboxed    = "com.apple.security.app-sandbox"
	inheritPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>` + sandboxed + `</key><true/>
<key>com.apple.security.inherit</key><true/>
</dict></plist>
`
)

// checkInherit reports what keeps the programs named from starting: that they
// aren't among others, the paths of those in the bundle, or that the app has
// no sandbox, by the entitlements in the file, which is called name.
func checkInherit(names, others []string, name, file string) error {
	for _, n := range names {
		if !slices.ContainsFunc(others, func(p string) bool { return filepath.Base(p) == n }) {
			return fmt.Errorf("codesign: Inherit: the bundle has no further program %q", n)
		}
	}
	if name != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("codesign: Entitlements: %w", err)
		}
		var e map[string]any
		if _, err := plist.Unmarshal(data, &e); err != nil {
			return fmt.Errorf("codesign: %s: %w", name, err)
		}
		if on, _ := e[sandboxed].(bool); on {
			return nil
		}
	}
	return errors.New("codesign: Inherit is for an app whose Entitlements have " + sandboxed)
}

// otherPrograms lists the files in the bundle's Contents/MacOS other
// than the one Info.plist names as the bundle's program, and returns the
// bundle's identifier.
func otherPrograms(bundle string) (id string, others []string, err error) {
	data, err := os.ReadFile(filepath.Join(bundle, "Contents", "Info.plist"))
	if err != nil {
		return "", nil, err
	}
	var info struct{ CFBundleExecutable, CFBundleIdentifier string }
	if _, err := plist.Unmarshal(data, &info); err != nil {
		return "", nil, fmt.Errorf("codesign: %s: %w", bundle, err)
	}
	dir := filepath.Join(bundle, "Contents", "MacOS")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, err
	}
	for _, e := range entries {
		if e.Name() != info.CFBundleExecutable {
			others = append(others, filepath.Join(dir, e.Name()))
		}
	}
	return info.CFBundleIdentifier, others, nil
}

// notarize submits bundle to Apple, waits, and staples the ticket.
func notarize(ctx context.Context, r *Run, profile, bundle string) error {
	dir, err := os.MkdirTemp("", "notary-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	zip := filepath.Join(dir, "bundle.zip")
	if err := r.Exec(ctx, "ditto", "-c", "-k", "--keepParent", bundle, zip); err != nil {
		return err
	}
	var out bytes.Buffer
	cmd := r.Command(ctx, "xcrun", "notarytool", "submit", zip,
		"--keychain-profile", profile, "--wait", "--output-format", "json")
	cmd.Stdout = &out
	runErr := r.run(cmd)
	r.Logf("%s", out.String())
	// notarytool can exit 0 for a submission that Apple refused: only
	// the status says.
	var res struct{ ID, Status string }
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		if runErr != nil {
			return runErr
		}
		return fmt.Errorf("notarytool: unreadable answer: %w", err)
	}
	if res.Status != "Accepted" {
		if res.ID != "" {
			// Apple's reasons, into the step's log.
			_ = r.Exec(ctx, "xcrun", "notarytool", "log", res.ID, "--keychain-profile", profile)
		}
		return fmt.Errorf("notarytool: submission %s: status %q", res.ID, res.Status)
	}
	return r.Exec(ctx, "xcrun", "stapler", "staple", bundle)
}
