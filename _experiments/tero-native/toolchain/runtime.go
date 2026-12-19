// Isolated compiler experiment only. No replacement of any existing runtime function.
// Both the map header and group are ordinary GC-traced Go allocations, with the
// standard seeded hashes installed before the function returns.
package maps

import (
	"internal/abi"
	"unsafe"
)

func pairMapType() *abi.MapType {
	return (*abi.MapType)(unsafe.Pointer(abi.TypeOf(map[string]string(nil))))
}

// Expose values by copy. No mutable pointers to map entries cross this boundary.
// The fallback is standard Go iteration for grown maps or holes.
func ProbeReadPair(m map[string]string) (k0, v0, k1, v1 string, ok bool) {
	h := *(**Map)(unsafe.Pointer(&m))
	if h == nil || h.used != 2 || h.dirLen != 0 || h.writing != 0 || h.dirPtr == nil {
		return
	}
	g := groupReference{data: h.dirPtr}
	if g.ctrls().get(0)&ctrlEmpty != 0 || g.ctrls().get(1)&ctrlEmpty != 0 {
		return
	}
	t := pairMapType()
	return *(*string)(g.key(t, 0)), *(*string)(g.elem(t, 0)),
		*(*string)(g.key(t, 1)), *(*string)(g.elem(t, 1)), true
}

func ProbeMakePair(k0, v0, k1, v1 string) map[string]string {
	if k0 == k1 {
		return map[string]string{k1: v1}
	}
	h := new(Map)
	h.seed = uintptr(rand())
	t := pairMapType()
	h.growToSmall(t)
	g := groupReference{data: h.dirPtr}
	first, second := g.key(t, 0), g.key(t, 1)
	*(*string)(first), *(*string)(g.elem(t, 0)) = k0, v0
	*(*string)(second), *(*string)(g.elem(t, 1)) = k1, v1
	g.ctrls().set(0, ctrl(h2(t.Hasher(first, h.seed))))
	g.ctrls().set(1, ctrl(h2(t.Hasher(second, h.seed))))
	h.used = 2
	return *(*map[string]string)(unsafe.Pointer(&h))
}
