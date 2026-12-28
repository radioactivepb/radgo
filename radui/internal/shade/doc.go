// Package shade reads the language of package effect, a subset of GLSL ES
// 3.00, runs it on the CPU, and writes it out for graphics cards.
//
// [Compile] goes once over the text. What it makes, a [Program], is no longer
// quite what was written: expressions have no side effects any more, since
// Direct3D's and Metal's languages leave their order open where GLSL doesn't,
// and assignments inside them have become statements of their own. Whatever
// GLSL leaves undefined is settled here (see package effect's DESIGN.md), so
// that each output can say the same.
//
// [Program.CPU] is the output for the CPU, [Program.SPIRV] for Vulkan,
// [Program.HLSL] for Direct3D and [Program.Metal] for Metal.
// [Program.Block] packs the uniforms for the last three.
package shade
