// The wave as the green line of an oscilloscope, which glows on for a moment.
uniform sampler2D wave;

void mainImage(out vec4 color, in vec2 pos) {
	vec2 uv = pos / iResolution.xy;
	float glow = texture(tube, uv).r * 0.86;

	// The distance to the line, not only the one straight up or down: so a
	// steep part is as thin as a flat one.
	float dx = 1.0 / iResolution.x;
	float y0 = 0.5 + 0.42 * texture(wave, vec2(uv.x - dx, 0.5)).r;
	float y1 = 0.5 + 0.42 * texture(wave, vec2(uv.x + dx, 0.5)).r;
	float slope = (y1 - y0) * iResolution.y / 2.0;
	float d = abs(pos.y - 0.5 * (y0 + y1) * iResolution.y) / sqrt(1.0 + slope * slope);
	float width = max(1.2, iResolution.y / 400.0);
	float line = exp(-d * d / (width * width)) + 0.25 * exp(-d / (width * 6.0));
	color = vec4(max(glow, line), 0.0, 0.0, 1.0);
}
