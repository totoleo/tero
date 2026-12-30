//go:build linux && amd64 && !android && !purego

package codec

// hasMaskedBytes checks both CPUID and the OS's extended register state.
func hasMaskedBytes() bool

func init() {
	x64MaskedBytes = hasMaskedBytes()
}
