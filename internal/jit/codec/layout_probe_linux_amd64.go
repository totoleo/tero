//go:build linux && amd64 && gc && !race && !asan && !msan && !appengine && !android && !purego && ((go1.20 && !go1.21) || (go1.27 && !go1.28 && goexperiment.mapsplitgroup))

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
	"math/bits"
	"runtime"
	"unsafe"
)

// The 1.20.14 bucket and 1.27.5 mapsplitgroup group have the same prefix
// for map[string]string. Compare string headers as words only. Never turn a
// candidate string address into a pointer or follow it into the payload.
type planeProbeString struct {
	data uintptr
	size int
}

type planeProbeBlock struct {
	control [8]byte
	keys    [8]planeProbeString
	values  [8]planeProbeString
}

// Go 1.20.14 runtime/map.go, hmap and bmap.
type planeProbeBucket struct {
	planeProbeBlock
	overflow uintptr
}

type planeProbeLegacy struct {
	count     int
	flags     byte
	b         byte
	noverflow uint16
	seed      uint32
	buckets   *planeProbeBucket
	old       uintptr
}

// Go 1.27.5 internal/runtime/maps.Map and reflectdata.MapGroupType.
type planeProbeSplit struct {
	count                 uint64
	seed                  uintptr
	group                 *planeProbeBlock
	dirLen                int
	depth, shift, writing byte
}

// Use only with the private map in probeStringPlanes after the exact
// runtime version has been checked. Never interpret a directory as a group.
func probePlaneBlock(kind uint8, header unsafe.Pointer, count int) *planeProbeBlock {
	switch kind {
	case 1:
		h := (*planeProbeLegacy)(header)
		// Only iterator and oldIterator may be set.
		if h.count != count || h.flags&^3 != 0 || h.b != 0 || h.noverflow != 0 ||
			h.old != 0 || h.buckets == nil || h.buckets.overflow != 0 {
			return nil
		}
		return &h.buckets.planeProbeBlock
	case 2:
		h := (*planeProbeSplit)(header)
		if h.count == uint64(count) && h.dirLen == 0 && h.writing == 0 {
			return h.group
		}
	}
	return nil
}

func (s planeProbeString) matches(want string) bool {
	return s.size == len(want) && s.data == uintptr(unsafe.Pointer(unsafe.StringData(want)))
}

func (b *planeProbeBlock) matches(kind, mask uint8, keys, values *[8]string) bool {
	for i, c := range b.control {
		if mask&(1<<i) == 0 {
			if (kind == 1 && c > 1) || (kind == 2 && c != 0x80) {
				return false
			}
			continue
		}
		if (kind == 1 && c < 5) || (kind == 2 && c >= 0x80) ||
			!b.keys[i].matches(keys[i]) || !b.values[i].matches(values[i]) {
			return false
		}
	}
	return true
}

// probeStringPlanes returns 1 for a verified legacy bucket, 2 for a
// verified split group and 0 to keep the portable path.
func probeStringPlanes() uint8 {
	var kind uint8
	switch runtime.Version() {
	case "go1.20.14":
		kind = 1
	case "go1.27.5-X:mapsplitgroup":
		kind = 2
	default:
		return 0
	}

	keys := [...]string{"a", "bb", "ccc", "dddd", "eeeee", "ffffff", "ggggggg", "hhhhhhhh"}
	values := [...]string{"v-0", "v-01", "v-012", "v-0123", "v-01234", "v-012345", "v-0123456", "v-01234567"}
	m := make(map[string]string)
	h := *(*unsafe.Pointer)(unsafe.Pointer(&m))
	if h == nil {
		return 0
	}
	var mask uint8
	check := func() bool {
		b := probePlaneBlock(kind, h, bits.OnesCount8(mask))
		return b != nil && b.matches(kind, mask, &keys, &values)
	}
	for i, k := range keys {
		m[k] = values[i]
		mask |= 1 << i
		if !check() {
			return 0
		}
	}
	// Leading and interior holes, then a completely empty block.
	for _, i := range [...]int{0, 4, 1, 2, 3, 5, 6, 7} {
		delete(m, keys[i])
		mask &^= 1 << i
		if !check() {
			return 0
		}
	}
	for i, k := range keys {
		m[k] = values[i]
	}
	mask = 0xff
	if !check() {
		return 0
	}
	m["ninth"] = ""
	if len(m) != 9 || (kind == 1 && (*planeProbeLegacy)(h).b == 0) ||
		(kind == 2 && (*planeProbeSplit)(h).dirLen <= 0) {
		return 0
	}
	// Shrinking len back to eight must not make the large map eligible.
	delete(m, "ninth")
	if len(m) != 8 || probePlaneBlock(kind, h, 8) != nil {
		return 0
	}
	runtime.KeepAlive(m)
	return kind
}
