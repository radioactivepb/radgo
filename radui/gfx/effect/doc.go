// Package effect draws moving pictures that an app describes with small
// programs, one for the colour of each pixel: visualizers for music, animated
// backgrounds, transitions.
//
// The programs are written once, in the language that Shadertoy and WebGL use,
// and radgo runs them. An app needs no tools for that and ships none.
//
// # When to use it
//
// Use it when each pixel has a colour of its own that changes all the time.
// For shapes, text and pictures that move, draw them on a gfx.Canvas. The
// programs come with the app or from its users: one that is wrong, endless or
// far too slow is refused by New, and none can reach anything but the values
// and pictures that the app gives it.
//
// # Quick start
//
// The function mainImage gets the place of a pixel and gives its colour:
//
//	fx, err := effect.New(effect.Layer{Source: `
//		void mainImage(out vec4 color, in vec2 pos) {
//			vec2 uv = pos / iResolution.xy; // from 0 to 1
//			color = vec4(0.5 + 0.5 * cos(iTime + uv.xyx + vec3(0, 2, 4)), 1.0);
//		}`})
//
// The widget of package widget/effectview shows it in a window. Or a widget of
// your own calls [Effect.Step] with the time that has passed and [Effect.Draw]
// when it paints. If a program has a mistake, New says in which line.
//
// # Layers
//
// An effect can have several pictures, its layers. They are drawn in their
// order, and the last one is shown. A program reads the picture of any layer
// by its name. If that one comes later, or is the program's own, it gets the
// picture of the last frame. So a layer can move, turn and fade what it drew
// before, which is what makes the trails and tunnels of music visualizers:
//
//	effect.Layer{Name: "canvas", Float: true, Source: `
//		uniform float bass;
//		uniform sampler2D wave;
//		void mainImage(out vec4 color, in vec2 pos) {
//			vec2 uv = pos / iResolution.xy;
//			vec2 closer = (uv - 0.5) * (0.985 - 0.02 * bass) + 0.5;
//			vec3 old = texture(canvas, closer).rgb * 0.97;
//			float y = 0.5 + 0.3 * texture(wave, vec2(uv.x, 0.5)).r;
//			float line = smoothstep(0.01, 0.0, abs(uv.y - y));
//			color = vec4(old + line * vec3(0.2, 0.7, 1.0), 1.0);
//		}`}
//
// The app gives the uniforms their values: numbers with [Effect.Set], rows of
// numbers such as a wave or a spectrum with [Effect.SetData], pictures with
// [Effect.SetImage].
//
// # The language
//
// It is a part of GLSL ES 3.00. There are float, int, uint, bool, their
// vectors, square matrices, arrays, structs, functions, if, for, #define and
// #if, and GLSL's functions for numbers, vectors, matrices and textures. Where
// a float is needed, a whole number will do.
//
// These have their value already, as on Shadertoy:
//
//	vec3  iResolution  the size of the layer in pixels; z is 1
//	float iTime        seconds since the beginning
//	float iTimeDelta   seconds since the last frame
//	float iFrameRate   frames a second
//	int   iFrame       the number of the frame, from 0 on
//	vec4  iMouse       xy: where the pointer was last held down, in pixels;
//	                   zw: where it was pressed. z is below zero once it is
//	                   released, w but in the first frame.
//
// Places are counted from the bottom left, in layers and in pictures. Only
// red, green and blue of the last layer are shown; it covers what is below.
//
// What is different from GLSL:
//
//   - It has to be clear how often a loop runs at most: one of its conditions
//     compares a variable with a constant, and only the loop's last part
//     changes that variable, by a constant. There is no while and no do.
//   - A program that is too much work for a pixel is refused.
//   - There is no switch, no discard, and no texture with three sides.
//     Textures have no smaller versions of themselves, so textureLod is the
//     same as texture.
//   - A variable without a value is zero. A number in brackets beyond the end
//     of an array means its last element, and a whole number divided by zero
//     is zero. GLSL leaves these open.
//
// # Speed
//
// In a window with a gpu renderer (gfx/gpu) the graphics card draws effects:
// with Vulkan on Linux, Direct3D 11 on Windows and Metal on the Mac. The
// processor draws them on all its cores where there is no such window or card,
// during the first moments, while the card's driver translates the programs,
// and after a card has failed. One doesn't see the change.
//
// When a frame takes too long on either, [Effect.Draw] works in fewer pixels
// and scales the picture up, so that an effect gets softer and not slower.
// iResolution is that smaller size then.
//
// For the card to draw, Draw has to get the canvas of the window itself: in a
// widget, the Canvas field of widget.Painter. Something that is wrapped around
// it gets the processor's picture.
//
// # Programs from others
//
// A program that a user has loaded from somewhere can't read memory or files,
// can't run on without an end, and nothing of its text gets to the driver, only
// what radgo has understood and written anew. Nor can it hold up the graphics
// card for long, whatever it asks for. Three things are left to the app. Such a
// program can still be heavy, and take power. A fault in a driver can have it stop
// the graphics card for a moment: after two or three times radgo draws that
// program with the processor until the app ends. And it can flash, which is
// dangerous for some people: let the user stop it easily.
//
// # Status
//
// Experimental: new in 1.3, on the graphics card since 1.4.
package effect
