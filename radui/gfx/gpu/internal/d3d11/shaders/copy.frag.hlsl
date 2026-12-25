Texture2D<float4> source : register(t0);

float4 main(float4 position : SV_Position, nointerpolation int2 shift : SHIFT) : SV_Target {
	return source.Load(int3(int2(position.xy) + shift, 0));
}
