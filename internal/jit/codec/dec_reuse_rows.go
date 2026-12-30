//go:build arm64 || amd64

/*
 * Copyright 2026 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package codec

import (
	"reflect"
	"unsafe"
)

// Cap newly recovered inner tables by their current entry count. This
// limits the cost of clearing them after large frames. Go does not expose
// the capacity of an externally preallocated or manually shrunk map.
const maxRowMapEntries = 64

// Neither a Go map's length nor a slice's capacity reveals the size
// of a hidden backing allocation. Renew a fraction of row storage on
// each scheduled visit without keeping the original objects alive.
const (
	rowMapRenewalPeriod = 64
	rowMapRenewalStep   = 8
	renewalGroups       = rowMapRenewalPeriod / rowMapRenewalStep
	renewEveryGroup     = renewalGroups + 1
)

func (s *reuseStash) renewStorage(p unsafe.Pointer) bool {
	if s.renewGroup == 0 {
		return false
	}
	u := uintptr(p)
	group := uint8(reuseHash(u)%renewalGroups) + 1
	return s.renewGroup == renewEveryGroup || s.renewGroup == group
}

// A []*T field can use either the native loop or a per-child decoder,
// depending on the struct pointers in the stash. This affects partial
// results and error offsets on malformed input. For such roots keep the
// original harvesting order, including the bounded alias table.
func containsStructList(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if containsStructList(t.Field(i).Type, seen) {
				return true
			}
		}
	case reflect.Map:
		return containsStructList(t.Key(), seen) || containsStructList(t.Elem(), seen)
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Pointer && t.Elem().Elem().Kind() == reflect.Struct {
			return true
		}
		return containsStructList(t.Elem(), seen)
	case reflect.Array, reflect.Pointer:
		return containsStructList(t.Elem(), seen)
	}
	return false
}

// A row is an unnamed slice of string maps, or a nested list of rows.
type reuseRow struct {
	key   uintptr
	width uintptr
	next  *reuseRow
	table *reuseMapInfo
}

// Called with reusePlanMu held. Stop at named/unsupported containers.
func buildMapRowLocked(t reflect.Type, depth int) *reuseRow {
	if depth >= maxHarvestDepth || t.Kind() != reflect.Slice || t.PkgPath() != "" || t.Elem().PkgPath() != "" {
		return nil
	}
	elem := t.Elem()
	r := &reuseRow{key: rtypeKey(elem), width: elem.Size()}
	switch {
	case elem == reflect.TypeOf(map[string]string(nil)):
		r.table = buildReuseMapInfoLocked(elem)
	case elem.Kind() == reflect.Slice:
		r.next = buildMapRowLocked(elem, depth+1)
		if r.next == nil {
			return nil
		}
	default:
		return nil
	}
	return r
}

func (r *reuseRow) harvest(s *reuseStash, data unsafe.Pointer, n, capacity, depth int) {
	// Bound the number of rows visited, including those we retire.
	// Reserve all visible capacity before visiting any children.
	if depth >= maxHarvestDepth || data == nil || n <= 0 || capacity > maxStashStructs ||
		len(s.ranges) >= maxStashSlices || s.totalSlices >= maxStashSlices ||
		!s.markSeen(data) || !s.reserve(data, capacity, r.width) {
		return
	}
	// Only lend the visible prefix. Do not read or clear the hidden
	// tail. A retired slice can still contribute its children,
	// whose replacement schedule is independent of the parent.
	if !s.renewStorage(data) {
		s.pushSlice(r.key, data, n)
	}
	if r.next != nil {
		children := unsafe.Slice((*sliceHeader)(data), n)
		for _, ch := range children {
			r.next.harvest(s, ch.data, ch.len, ch.cap, depth+1)
		}
		clearSlice(children)
		return
	}
	tables := unsafe.Slice((*map[string]string)(data), n)
	if depth+1 < maxHarvestDepth {
		for i, m := range tables {
			if s.totalMaps >= maxStashMaps {
				break
			}
			if len(m) > maxRowMapEntries {
				continue
			}
			raw := *(*unsafe.Pointer)(unsafe.Pointer(&tables[i]))
			if s.renewStorage(raw) {
				continue
			}
			harvestMap(r.table, raw, s, depth+1)
		}
	}
	clearSlice(tables)
}
