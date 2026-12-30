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
	"runtime"
	"testing"
	"unsafe"
)

func TestProbeStringPlanes(t *testing.T) {
	var want uint8
	switch runtime.Version() {
	case "go1.20.14":
		want = 1
	case "go1.27.5-X:mapsplitgroup":
		want = 2
	}
	for n := 0; n < 32; n++ {
		if got := probeStringPlanes(); got != want {
			t.Fatalf("%s probe %d returned %d, want %d", runtime.Version(), n, got, want)
		}
	}
	t.Logf("%s layout=%d", runtime.Version(), want)
}

func TestProbeStringPlanesOffsets(t *testing.T) {
	var legacy planeProbeLegacy
	var split planeProbeSplit
	var bucket planeProbeBucket
	var block planeProbeBlock
	if unsafe.Offsetof(legacy.count) != 0 || unsafe.Offsetof(legacy.flags) != 8 ||
		unsafe.Offsetof(legacy.b) != 9 || unsafe.Offsetof(legacy.noverflow) != 10 ||
		unsafe.Offsetof(legacy.buckets) != 16 || unsafe.Offsetof(legacy.old) != 24 ||
		unsafe.Offsetof(bucket.planeProbeBlock) != 0 || unsafe.Offsetof(bucket.overflow) != 264 ||
		unsafe.Sizeof(bucket) != 272 {
		t.Fatal("unexpected legacy bucket layout")
	}
	if unsafe.Offsetof(split.count) != 0 || unsafe.Offsetof(split.group) != 16 ||
		unsafe.Offsetof(split.dirLen) != 24 || unsafe.Offsetof(split.writing) != 34 {
		t.Fatal("unexpected split group header")
	}
	if unsafe.Offsetof(block.control) != 0 || unsafe.Offsetof(block.keys) != 8 ||
		unsafe.Offsetof(block.values) != 136 || unsafe.Sizeof(block) != 264 ||
		unsafe.Sizeof(block.keys[0]) != 16 || unsafe.Offsetof(block.keys[0].size) != 8 {
		t.Fatal("unexpected string planes")
	}
}

func TestProbeStringPlanesHeaderGuards(t *testing.T) {
	var b planeProbeBucket
	h := planeProbeLegacy{count: 3, buckets: &b}
	header := unsafe.Pointer(&h)
	for i := 0; i < 256; i++ {
		h.flags = byte(i)
		if got := probePlaneBlock(1, header, 3); (got == nil) != (i > 3) {
			t.Fatalf("unexpected legacy flags %#x", i)
		}
	}
	h.flags = 0
	for _, bad := range []planeProbeLegacy{
		{count: 3}, {count: 2, buckets: &b},
		{count: 3, buckets: &b, b: 1}, {count: 3, buckets: &b, noverflow: 1},
		{count: 3, buckets: &b, old: 1}, {count: 3, buckets: &planeProbeBucket{overflow: 1}},
	} {
		if probePlaneBlock(1, unsafe.Pointer(&bad), 3) != nil {
			t.Fatalf("accepted legacy header %+v", bad)
		}
	}
	s := planeProbeSplit{count: 3, group: &b.planeProbeBlock}
	if got := probePlaneBlock(2, unsafe.Pointer(&s), 3); got != s.group {
		t.Fatal("rejected single group")
	}
	for _, bad := range []planeProbeSplit{
		{count: 3}, {count: 2, group: s.group},
		{count: 3, group: s.group, dirLen: 1}, {count: 3, group: s.group, writing: 1},
	} {
		if probePlaneBlock(2, unsafe.Pointer(&bad), 3) != nil {
			t.Fatalf("accepted split header %+v", bad)
		}
	}
}

func TestProbeStringPlanesOccupancy(t *testing.T) {
	keys := [...]string{"k0", "k11", "k22", "k33", "k44", "k55", "k66", "k77"}
	values := [...]string{"v00", "v11", "v22", "v33", "v44", "v55", "v66", "v77"}
	words := func(s string) planeProbeString {
		return planeProbeString{uintptr(unsafe.Pointer(unsafe.StringData(s))), len(s)}
	}
	for _, kind := range []uint8{1, 2} {
		var b planeProbeBlock
		for i := range keys {
			b.keys[i], b.values[i] = words(keys[i]), words(values[i])
		}
		for mask := 0; mask <= 255; mask++ {
			for i := range keys {
				if mask&(1<<i) != 0 {
					b.control[i] = 5
				} else if kind == 1 {
					b.control[i] = 1
				} else {
					b.control[i] = 0x80
				}
			}
			if !b.matches(kind, byte(mask), &keys, &values) {
				t.Fatalf("kind %d rejected mask %#x", kind, mask)
			}
			for i := range b.control {
				if b.matches(kind, byte(mask)^(1<<i), &keys, &values) {
					t.Fatalf("kind %d accepted mask %#x with slot %d inverted", kind, mask, i)
				}
			}
		}
		for i := 0; i < 256; i++ {
			b.control[0] = byte(i)
			full := (kind == 1 && i >= 5) || (kind == 2 && i < 128)
			empty := (kind == 1 && i < 2) || (kind == 2 && i == 128)
			if b.matches(kind, 0xff, &keys, &values) != full ||
				b.matches(kind, 0xfe, &keys, &values) != empty {
				t.Fatalf("kind %d unexpected control %#x", kind, i)
			}
		}
		b.control[0] = 5
		for i := range keys {
			bad := b
			bad.keys[i].data = 1
			if bad.matches(kind, 0xff, &keys, &values) {
				t.Fatalf("kind %d accepted bad key pointer at %d", kind, i)
			}
			bad = b
			bad.values[i].size++
			if bad.matches(kind, 0xff, &keys, &values) {
				t.Fatalf("kind %d accepted bad value length at %d", kind, i)
			}
		}
	}
}
