//go:build !radgo_no_heaac

package aac

// highEfficiency is the switch for the parts that HE-AAC adds to AAC-LC:
// spectral band replication (sbr*.go, qmf.go) and parametric stereo (ps.go).
// With the build tag radgo_no_heaac it is false. The program then has none of
// that code, and HE-AAC files play by their AAC-LC core. To make that the
// rule for everyone, swap the build constraints of heaac.go and heaac_off.go.
const highEfficiency = true
