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
// A widget calls [Effect.Step] with the time that has passed and [Effect.Draw]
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
// For now the processor draws effects, on all its cores. When that takes too
// long, [Effect.Draw] works in fewer pixels and scales the picture up, so that
// an effect gets softer and not slower. iResolution is that smaller size then.
//
// # Status
//
// Experimental: new in 1.3 (radgo #709). The graphics card doesn't draw
// effects yet, and what it needs may change the API.
package effect
