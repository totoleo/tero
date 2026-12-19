package maps

import runtimeMaps "internal/runtime/maps"

func ProbeGroupFor(m map[string]string) (runtimeMaps.ProbeGroup, bool) {
	return runtimeMaps.ProbeGroupFor(m)
}
