package effect_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/effect"
)

// Bars that show a spectrum.
func Example() {
	fx, err := effect.New(effect.Layer{Source: `
		uniform sampler2D spectrum;
		void mainImage(out vec4 color, in vec2 pos) {
			vec2 uv = pos / iResolution.xy;
			float level = texture(spectrum, vec2(uv.x, 0.5)).r;
			color = uv.y < level ? vec4(0.2, 0.7, 1.0, 1.0) : vec4(0.0);
		}`})
	if err != nil {
		fmt.Println(err)
		return
	}

	// For each frame, such as in a widget's paint method:
	canvas := gfx.NewSurface(80, 40)
	if err := fx.SetData("spectrum", []float32{1, 0.5, 0.25, 0}); err != nil {
		fmt.Println(err)
	}
	fx.Step(time.Second / 60)
	fx.Draw(canvas, gfx.Rect{W: 80, H: 40})

	fmt.Println(canvas.At(5, 20), canvas.At(70, 20))
	// Output: {51 179 255 255} {0 0 0 255}
}

// A mistake is reported with its place.
func ExampleNew() {
	_, err := effect.New(effect.Layer{Name: "glow", Source: `void mainImage(out vec4 color, in vec2 pos) {
	color = vec4(brightness);
}`})
	fmt.Println(err)
	// Output: effect: glow:2:15: there is no brightness
}

// A picture to save, in a size of one's choice.
func ExampleEffect_Render() {
	fx, err := effect.New(effect.Layer{Source: `
		void mainImage(out vec4 color, in vec2 pos) {
			color = vec4(pos.x / iResolution.x, 0.0, 0.0, 1.0);
		}`})
	if err != nil {
		fmt.Println(err)
		return
	}
	s := fx.Render(256, 4)
	fmt.Println(s.W, s.H, s.At(0, 0), s.At(255, 0))
	// Output: 256 4 {0 0 0 255} {255 0 0 255}
}
