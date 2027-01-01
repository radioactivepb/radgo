// Command gpuhelper runs the graphics driver for an app that uses package gpu
// and is in Apple's App Sandbox, as every app in the App Store is. It is only
// for that: elsewhere the app's own program does this.
//
// It lies beside the app's program, as Contents/MacOS/gpuhelper, and is signed
// with the two entitlements com.apple.security.app-sandbox and
// com.apple.security.inherit and no others. Package gpu finds it there. Build
// it from the same module and with the same Go as the app, so that the two
// understand each other:
//
//	go build -o App.app/Contents/MacOS/gpuhelper git.radon.win/radon/radgo/radui/gfx/gpu/gpuhelper
//	codesign --sign "$IDENTITY" --options runtime --identifier com.example.app.gpuhelper \
//		--entitlements inherit.plist App.app/Contents/MacOS/gpuhelper
//
// and then sign the app. Package radlib/app/build does all of that; see
// build.Program and build.CodeSignOptions.
//
// Build the two at the same time. They compare which versions of radgo and Go
// they are from, but a radgo that go.mod or go.work takes from a folder has no
// version, and an old gpuhelper beside a newer app isn't always noticed then.
//
// If the app's module has a vendor folder, that lacks this program until
// go.mod names it:
//
//	go get -tool git.radon.win/radon/radgo/radui/gfx/gpu/gpuhelper
//	go mod vendor
//
// Without it, or if it doesn't start, the driver runs inside the app.
//
// Experimental: new in 1.4.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "gpuhelper: an app starts this program, in Apple's App Sandbox")
	os.Exit(2)
}
