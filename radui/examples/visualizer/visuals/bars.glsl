// The spectrum as bars that stand on a mirror.
uniform sampler2D spectrum;
uniform float bass;

const float BARS = 48.0;

void mainImage(out vec4 color, in vec2 pos) {
	vec2 uv = pos / iResolution.xy;
	vec3 c = mix(vec3(0.02, 0.02, 0.05), vec3(0.06, 0.03, 0.12), uv.y) * (1.0 + bass);

	float x = (uv.x - 0.04) / 0.92 * BARS;
	float n = floor(x);
	if (n >= 0.0 && n < BARS) {
		float level = texture(spectrum, vec2((n + 0.5) / BARS, 0.5)).r;
		float ground = 0.28;
		bool below = uv.y < ground;
		float y = below ? (ground - uv.y) / 0.45 : (uv.y - ground) / 0.66;
		float edge = BARS / 0.92 / iResolution.x; // a pixel, in bars
		float f = fract(x);
		float side = smoothstep(0.1, 0.1 + edge, f) * smoothstep(0.9, 0.9 - edge, f);
		float top = smoothstep(0.0, 1.5 / iResolution.y, max(level, 0.006) - y);
		vec3 bar = mix(vec3(0.1, 0.55, 1.0), vec3(1.0, 0.25, 0.6), n / BARS);
		bar = mix(bar * 0.55, bar + 0.15, clamp(y, 0.0, 1.0));
		c = mix(c, bar, side * top * (below ? 0.35 * (1.0 - clamp(y / 0.5, 0.0, 1.0)) : 1.0));
	}
	color = vec4(c, 1.0);
}
