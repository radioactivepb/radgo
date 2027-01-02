// Package gpu draws windows with the graphics card instead of the
// processor. An app makes one Renderer and gives it to its windows:
//
//	card := gpu.New(nil)
//	w, err := app.NewWindow(window.Options{Title: "Hello", Renderer: card})
//
// Everything else stays as it is: widgets need no change, and what an app
// draws itself goes through the same [gfx.Canvas]. The picture is the same
// as the CPU renderer's to within a level or two of 255 in a colour.
//
// # Where it works
//
// On Windows, with a card for Direct3D 11 (feature level 11.0, which cards
// have had since about 2010). On Macs with Apple silicon. On Linux with
// Wayland, on 64-bit x86 and Arm, with a driver for Vulkan 1.3. Elsewhere, and
// when anything goes wrong, windows are drawn by the CPU renderer as without this package, so an app
// needs no fallback of its own. Menus and other popups are drawn with the
// card on Linux and macOS; on Windows the CPU draws them.
// [window.Window.RendererInfo] says which one draws and why. Setting the
// environment variable RADUI_GPU to off, no, false or 0 turns the package
// off. On 64-bit Windows, RADUI_GPU=d3d12 draws with Direct3D 12, if the
// card's driver has it. That is for trying it out: the pictures are the same.
//
// Two things that an app draws itself can differ. Text on a canvas that the
// app declared opaque (window.Options without Translucent, and never made
// translucent since) is antialiased in colour, if the desktop wants that,
// whether or not something opaque was painted under it; in a translucent
// window, menus included, it is so where an opaque solid colour is under it,
// but not on opaque pictures and gradients. And blurs with a very large
// radius that feed further filters can be off by more than a level or two in
// a few pixels.
//
// # HDR video
//
// On a screen that can be brighter than white, video with HDR (PQ and HLG)
// that is drawn on the window, by widget/videoview for example, shows its
// light, as far as the screen has it. White in the video is the white of the
// window, and everything else in the window keeps its colours. Only highlights
// that are still too bright for the screen are toned down. Video that is drawn
// in a layer ([gfx.Canvas].SaveLayer, a blur or another filter) looks as it
// does on other screens.
//
// This works on Linux with Wayland, where the compositor has version 1 of
// color-management-v1 with what HDR needs, as KWin 6.7 has, and where HDR is
// turned on for the screen; on Windows 10 version 1803 and later, where HDR is
// turned on in its display settings; and on macOS 14 and later, on the screens
// of Macs that get brighter than white, mostly in a room that isn't too bright.
// On Windows a translucent window has none, and neither has one that is drawn
// with Direct3D 12. The window changes to HDR shortly after such a video
// begins, back after it ends, and not more often than once a second; it takes
// two to three times the card's memory for its pictures meanwhile, and a Mac's
// screen more power. window.RendererInfo.HDR says whether it is so now. Setting
// the environment variable RADUI_HDR to off, no, false or 0 turns it off.
// KWin's setting for the intensity of sRGB colours goes for the whole window,
// such a video included.
//
// # What it needs
//
// Nothing is linked in or shipped with the app, which remains one file, except
// in Apple's App Sandbox (see below).
//
// The graphics driver, which is part of the system, runs in a process of its
// own, a helper that the app starts and shares memory with. If the driver
// crashes or hangs, the helper ends and the window goes on with the CPU
// renderer. The helper also ends when the last window closes, and with the
// app. It protects from drivers that fail, not from hostile ones: it runs
// with the rights of the user, as the app does.
//
// On Linux the helper is a few hundred bytes of machine code that load the
// system's Vulkan driver. On Windows and on Macs it is the app's own program,
// started a second time, which calls Direct3D or Metal and never gets to
// main. See the next section for what that means for an app. Should it not
// start there, because something on the computer forbids it, say, the driver
// runs inside the app, and one that crashes takes the app along;
// RendererInfo.NoHelper has the reason. A driver that has failed in a helper
// is never run inside the app afterwards.
//
// A window that lost the card goes back to it by itself after some seconds, and
// after ten minutes if that happens again and again. While there is no card
// at all, as during an update of the driver on Windows, it asks at least once
// a minute.
//
// NVIDIA's driver for Linux keeps a little memory for each frame until the
// helper ends. After 1.6 million frames, or 7 hours of 60 a second, a new
// helper takes over at a moment when no window draws, or between two frames
// if none comes until there are four times as many. The windows show the same
// as before, and the app hears nothing of it.
//
// The card is opened in the background when the first window appears, so an
// app starts as fast as without it; the CPU renderer draws until then.
//
// # The app's program as the helper
//
// On Windows and on Macs with Apple silicon, a program that imports this
// package is started once more when its first window with a Renderer appears.
// This package's init function takes that second process over: it draws for
// the app and ends there. But Go sets up packages in the order of what they
// import and then of their import paths, so package variables and init
// functions of others can run in it before. They run at each start anyway;
// what matters is that they don't change anything outside the process, such
// as a file, a lock or a log. That belongs in main or in what main calls. An
// app that can't be started twice sets the environment variable
// RADUI_GPU_HELPER to off, before it makes its first window: the driver then
// runs inside the app.
//
// The second process shows up beside the app in the system's list of
// processes, with the app's name and the argument "gpu-helper". It has no
// window and no icon in the taskbar or the Dock.
//
// It costs little memory, although the lists of processes suggest more. A
// small window on Windows 11 with an integrated card uses about 12 MB of
// memory in the app and 17 MB in the helper, against 27 MB in the app when
// the driver runs there. What the system only reserves, "private bytes" or
// "commit size", grows by about 50 MB: 34 MB of that are a table in Go's
// crypto packages, which each process has and only programs in FIPS 140 mode
// use.
//
// # The helper in Apple's App Sandbox
//
// Apps in the Mac's App Store have to run in the App Sandbox, and there an app
// can't start its own program again: macOS ends it at once. So such an app
// ships a second, small program beside its own, Contents/MacOS/gpuhelper,
// which is signed to run in the app's sandbox. With radlib/app/build that is
//
//	Programs: []build.Program{{Name: "gpuhelper", Main: "git.radon.win/radon/radgo/radui/gfx/gpu/gpuhelper", OS: "darwin"}},
//	MacApp: build.MacAppOptions{Sign: build.CodeSign(&build.CodeSignOptions{
//		Identity:     identity,
//		Entitlements: "app.entitlements", // with com.apple.security.app-sandbox
//		Inherit:      []string{"gpuhelper"},
//	})},
//
// and the documentation of gpuhelper has the commands for doing it by hand.
// Without that program the driver runs inside the app, and
// RendererInfo.NoHelper says so. Apps outside the sandbox don't need it.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
// The package is new in 0.5, on Windows and macOS in 0.6, with a helper there
// in 0.7. Which cards and drivers it uses, and how, can change in any release;
// so can the picture, within the level or two said above. RADUI_GPU=off and
// RADUI_GPU_HELPER=off stay. RADUI_GPU=d3d12 is outside the promise: a release
// can take it away, or make Direct3D 12 what is used without it. The program
// gpuhelper is Experimental: new in 1.4. So is HDR: new in 1.5.
package gpu

import (
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/window"
)

// Options configure a Renderer. The zero Options are good for most apps.
type Options struct {
	// CacheBytes is how much of the card's memory pictures may take that
	// are kept for the next time they are drawn; 0 means 256 MiB. Those
	// that weren't drawn for longest go first, and those that weren't drawn for
	// half a minute too, except for the last quarter of CacheBytes and
	// for what the last frame with pictures drew. What one frame needs is
	// kept in any case. The windows of each window.App have a cache
	// of their own. A driver can take more than twice as much for it.
	CacheBytes int
}

// Renderer draws windows with the graphics card. All windows that are to
// use it should share one, since each Renderer opens the card for itself.
// They can belong to several window.Apps on different goroutines. It is a
// [window.Renderer]. A nil Renderer stands for the CPU renderer.
type Renderer struct {
	cacheBytes int
	inside     render.Renderer
}

var _ window.Renderer = (*Renderer)(nil)

// New returns a Renderer for [window.Options]. It doesn't open the card yet
// and can't fail. A nil opt means the defaults.
func New(opt *Options) *Renderer {
	r := &Renderer{cacheBytes: 256 << 20}
	if opt != nil && opt.CacheBytes > 0 {
		r.cacheBytes = opt.CacheBytes
	}
	r.setup()
	return r
}

// WindowRenderer is for package window. No app has a use for it.
//
// Experimental: it returns a type of an internal package, which changes with
// package window, so it is never part of the promise.
func (r *Renderer) WindowRenderer() *render.Renderer {
	if r == nil {
		return nil
	}
	return &r.inside
}
