package effectview_test

import (
	"context"
	"log"
	"math"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/effect"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/effectview"
	"git.radon.win/radon/radgo/radui/window"
)

// A window with slow waves of colour, as high as the app says.
func Example() {
	waves, err := effect.New(effect.Layer{Source: `
		uniform float height;
		void mainImage(out vec4 color, in vec2 pos) {
			vec2 uv = pos / iResolution.xy;
			float y = 0.5 + height * sin(uv.x * 6.0 + iTime);
			color = vec4(mix(vec3(0.0, 0.2, 0.4), vec3(0.1, 0.6, 0.7), smoothstep(0.0, 0.3, y - uv.y)), 1.0);
		}`})
	if err != nil {
		log.Fatal(err)
	}
	err = widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Waves", Renderer: gpu.New(nil)},
	}, func(*widget.Root) widget.Widget {
		view := effectview.New(waves)
		start := time.Now()
		view.OnFrame = func(now time.Time) {
			if err := waves.Set("height", 0.1+0.05*math.Sin(now.Sub(start).Seconds()/3)); err != nil {
				log.Print(err)
			}
		}
		return view
	})
	if err != nil {
		log.Fatal(err)
	}
}
