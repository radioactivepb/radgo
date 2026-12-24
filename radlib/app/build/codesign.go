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
		if o.Entitlements != "" {
			args = append(args, "--entitlements", r.Path(o.Entitlements))
		}
		// Inside out: further programs first, then the bundle, which
		// signs the main program and seals the rest.
		programs, err := os.ReadDir(filepath.Join(bundle, "Contents", "MacOS"))
		if err != nil {
			return err
		}
		if len(programs) > 1 {
			for _, p := range programs {
				path := filepath.Join(bundle, "Contents", "MacOS", p.Name())
				if err := r.Exec(ctx, "codesign", append(args[:len(args):len(args)], path)...); err != nil {
					return err
				}
			}
		}
		if err := r.Exec(ctx, "codesign", append(args[:len(args):len(args)], bundle)...); err != nil {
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
