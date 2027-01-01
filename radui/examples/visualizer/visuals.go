package main

import (
	_ "embed"

	"git.radon.win/radon/radgo/radui/gfx/effect"
)

// The programs of the visuals. They are text files, so an editor can colour
// them.
var (
	//go:embed visuals/tunnel.glsl
	tunnel string
	//go:embed visuals/tunnel-show.glsl
	tunnelShow string
	//go:embed visuals/bars.glsl
	bars string
	//go:embed visuals/scope.glsl
	scope string
	//go:embed visuals/scope-show.glsl
	scopeShow string
)

type visual struct {
	name   string
	layers []effect.Layer
}

// A layer that fades its own last picture keeps it in Float, or a grey haze
// would stay.
var visuals = []visual{
	{"Tunnel", []effect.Layer{{Name: "canvas", Float: true, Source: tunnel}, {Source: tunnelShow}}},
	{"Bars", []effect.Layer{{Source: bars}}},
	{"Scope", []effect.Layer{{Name: "tube", Float: true, Source: scope}, {Source: scopeShow}}},
}
