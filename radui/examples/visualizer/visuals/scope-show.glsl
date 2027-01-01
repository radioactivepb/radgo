void mainImage(out vec4 color, in vec2 pos) {
	vec2 uv = pos / iResolution.xy;
	float v = texture(tube, uv).r;
	vec2 grid = abs(fract(uv * vec2(10.0, 8.0) + 0.5) - 0.5) * iResolution.xy / vec2(10.0, 8.0);
	float lines = smoothstep(1.0, 0.0, min(grid.x, grid.y));
	vec3 c = vec3(0.01, 0.04, 0.03) + lines * vec3(0.02, 0.09, 0.06);
	color = vec4(c + v * vec3(0.25, 1.0, 0.5) + 0.5 * pow(v, 6.0), 1.0);
}
