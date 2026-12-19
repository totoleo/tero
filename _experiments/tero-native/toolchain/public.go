// Lab-only entry points in the Go maps package. Not part of the Tero patch.
package maps

import runtimeMaps "internal/runtime/maps"

func ProbeReadPair(m map[string]string) (string, string, string, string, bool) {
	return runtimeMaps.ProbeReadPair(m)
}

func ProbeMakePair(k0, v0, k1, v1 string) map[string]string {
	return runtimeMaps.ProbeMakePair(k0, v0, k1, v1)
}
func ProbeClear(m map[string]string) { clear(m) }
