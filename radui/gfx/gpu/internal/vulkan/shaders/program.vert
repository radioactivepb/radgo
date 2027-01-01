#version 450
// Covers the target with one triangle, for the programs of apps (program.go).
void main() {
	gl_Position = vec4(gl_VertexIndex == 1 ? 3 : -1, gl_VertexIndex == 2 ? 3 : -1, 0, 1);
}
