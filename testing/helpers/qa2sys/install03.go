package main

// Subcommands for app/install (radgo #19): install, install status,
// install make-bundle and uninstall, and the handler a double-click on a
// .qa2 file runs. Windows' "Installed apps" starts the installed copy
// with install.UninstallArg, which runs uninstall.

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/app/install"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

func init() {
	extra["install"] = doInstall
	extra["uninstall"] = doUninstall
	extra[install.UninstallArg] = doUninstall
	fallback = openQA2
}

// qa2App is what qa2sys installs as: the app ID autostart and notify use,
// and a file type of its own for the double-click item.
func qa2App() install.App {
	return install.App{
		ID: appID, Name: "qa2sys", Version: "0.3.0", Publisher: "radgo smoke kit",
		Summary: "radgo smoke test helper", Homepage: "https://git.radon.win/radon/radgo",
		Categories: []string{"Utility"},
		Types: assoc.Types{Files: []assoc.FileType{{
			MIME: "application/x-qa2", Patterns: []string{"*.qa2"},
			Description: "qa2 test file", UTI: "win.radon.qa2sys.qa2",
		}}},
		Icon: func(n int) image.Image {
			img := image.NewNRGBA(image.Rect(0, 0, n, n))
			for y := 0; y < n; y++ {
				for x := 0; x < n; x++ {
					img.Set(x, y, color.NRGBA{0x20, 0x80, 0xd0, 0xff})
				}
			}
			return img
		},
	}
}

func doInstall(args []string) {
	if len(args) > 0 && args[0] == "status" {
		installStatus()
		return
	}
	if len(args) > 1 && args[0] == "make-bundle" {
		makeBundle(args[1])
		return
	}
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	desktop := fs.Bool("desktop", false, "also a Desktop shortcut (Windows)")
	command := fs.String("command", "", "also ~/.local/bin/NAME (Linux)")
	keep := fs.Bool("keep", false, "leave the downloaded AppImage or .app where it is")
	fs.Parse(args)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	inst, err := install.Install(ctx, &install.Options{App: qa2App(), DesktopShortcut: *desktop, Command: *command, KeepSource: *keep})
	if err != nil {
		result("FAIL", "install: %v", err)
		return
	}
	fmt.Println("installed in:", inst.Dir)
	fmt.Println("program:", inst.Target)
	result("PASS", "install")
}

func installStatus() {
	inst, err := install.Find(appID)
	switch {
	case err != nil:
		result("FAIL", "install status: %v", err)
	case inst == nil:
		fmt.Println("not installed")
	default:
		fmt.Println("installed in:", inst.Dir)
		fmt.Println("program:", inst.Target)
		fmt.Println("version:", inst.Version, "at", inst.Installed.Local().Format(time.RFC1123))
		fmt.Println("partial:", yesNo(inst.Partial))
		fmt.Println("running installed copy:", yesNo(inst.Running))
		def, err := assoc.Default(qa2App().Types.Files[0].MIME)
		if err != nil {
			def = err.Error()
		}
		fmt.Println("opens .qa2 files:", def)
	}
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// makeBundle wraps a copy of qa2sys in DIR/qa2sys.app, for the macOS
// items: install moves bundles only.
func makeBundle(dir string) {
	if runtime.GOOS != "darwin" {
		result("NOTRUN", "make-bundle: macOS only")
		return
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	var b []byte
	if err == nil {
		b, err = os.ReadFile(exe)
	}
	bundle := filepath.Join(dir, "qa2sys.app")
	macos := filepath.Join(bundle, "Contents", "MacOS")
	if err == nil {
		err = os.MkdirAll(macos, 0o755)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(macos, "qa2sys"), b, 0o755)
	}
	if err == nil {
		plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>` + appID + `</string>
<key>CFBundleName</key><string>qa2sys</string>
<key>CFBundleExecutable</key><string>qa2sys</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>0.3.0</string>
<key>CFBundleDocumentTypes</key><array><dict>
<key>CFBundleTypeName</key><string>qa2 test file</string>
<key>CFBundleTypeRole</key><string>Viewer</string>
<key>LSHandlerRank</key><string>Owner</string>
<key>LSItemContentTypes</key><array><string>win.radon.qa2sys.qa2</string></array>
</dict></array>
<key>UTExportedTypeDeclarations</key><array><dict>
<key>UTTypeIdentifier</key><string>win.radon.qa2sys.qa2</string>
<key>UTTypeDescription</key><string>qa2 test file</string>
<key>UTTypeConformsTo</key><array><string>public.data</string></array>
<key>UTTypeTagSpecification</key><dict>
<key>public.filename-extension</key><array><string>qa2</string></array>
<key>public.mime-type</key><array><string>application/x-qa2</string></array>
</dict></dict></array>
</dict></plist>
`
		err = os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(plist), 0o644)
	}
	if err != nil {
		result("FAIL", "make-bundle: %v", err)
		return
	}
	fmt.Println("bundle:", bundle)
	fmt.Println("run:", filepath.Join(macos, "qa2sys"), "install")
	result("PASS", "make-bundle")
}

func doUninstall(args []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	err := install.Uninstall(ctx, appID, &install.UninstallOptions{
		OnUninstall: func(context.Context) error { fmt.Println("OnUninstall ran"); return nil },
	})
	var le *install.LeftoverError
	switch {
	case err == nil:
		result("PASS", "uninstall")
	case errors.Is(err, install.ErrNotInstalled):
		result("FAIL", "uninstall: not installed")
	case errors.As(err, &le):
		result("FAIL", "uninstall left %d files: %s", len(le.Paths), strings.Join(le.Paths, ", "))
	default:
		result("FAIL", "uninstall: %v", err)
	}
	waitIfDoubleClicked()
}

// openQA2 handles a .qa2 file the system asked qa2sys to open.
func openQA2(cmd string, args []string) bool {
	if !strings.HasSuffix(strings.ToLower(cmd), ".qa2") {
		return false
	}
	exe, _ := os.Executable()
	fmt.Println("opened:", cmd)
	fmt.Println("by:", exe)
	if inst, err := install.Find(appID); err == nil && inst != nil {
		fmt.Println("running installed copy:", yesNo(inst.Running))
	}
	waitIfDoubleClicked()
	return true
}

// waitIfDoubleClicked keeps a console window the system opened (Windows)
// until Enter, so the output can be read.
func waitIfDoubleClicked() {
	if runtime.GOOS != "windows" {
		return
	}
	fmt.Print("press Enter to close")
	bufio.NewReader(os.Stdin).ReadString('\n')
}
