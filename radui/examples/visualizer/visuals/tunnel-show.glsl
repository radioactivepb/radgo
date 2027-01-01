// The canvas goes above 1 where lines meet. This brings it into range.
void mainImage(out vec4 color, in vec2 pos) {
	vec2 uv = pos / iResolution.xy;
	vec3 c = texture(canvas, uv).rgb;
	c = 1.0 - exp(-1.6 * c);
	vec2 m = uv - 0.5;
	color = vec4(c * (1.0 - 0.9 * dot(m, m)), 1.0);
}
