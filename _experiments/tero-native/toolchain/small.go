// Standalone read experiment. This is intentionally NOT in a Tero checkout.
// This file is added only to the Go internal/runtime/maps package by -overlay.
package maps

import (
	"internal/abi"
	"unsafe"
)

type ProbeGroup struct {
	data groupReference
	mask bitset
}

// Use the current toolchain's own key, element and control accessors.
// Never return a reference to a live key or value. Callers hold the input
// map during enumeration and cannot invoke user callbacks inside the loop.
func ProbeGroupFor(m map[string]string) (ProbeGroup, bool) {
	h := *(**Map)(unsafe.Pointer(&m))
	if h == nil || h.used == 0 || h.dirLen != 0 || h.writing != 0 || h.dirPtr == nil {
		return ProbeGroup{}, false
	}
	g := groupReference{data: h.dirPtr}
	return ProbeGroup{g, g.ctrls().matchFull()}, true
}

func (g *ProbeGroup) NextStringPair() (k, v string, ok bool) {
	if g.mask == 0 {
		return "", "", false
	}
	i := g.mask.first()
	g.mask = g.mask.removeFirst()
	t := (*abi.MapType)(unsafe.Pointer(abi.TypeOf(map[string]string(nil))))
	return *(*string)(g.data.key(t, i)), *(*string)(g.data.elem(t, i)), true
}
