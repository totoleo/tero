//go:build (amd64 || arm64) && !race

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
	"bytes"
	"fmt"
	"reflect"
	"runtime"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
)

type rowReuseCase struct {
	Named  map[int32][]map[string]string `frugal:"1,default,map<i32:list<map<string:string>>>"`
	Nested [][][]map[string]string       `frugal:"2,default,list<list<list<map<string:string>>>>"`
	Flat   []map[string]string           `frugal:"3,default,list<map<string:string>>"`
}

func rowWire(t *testing.T, x any) []byte {
	t.Helper()
	b := make([]byte, EncodedSize(x))
	n, err := EncodeObject(b, nil, x)
	require.NoError(t, err)
	require.Equal(t, len(b), n)
	return b
}

func TestReuseRowsAlias(t *testing.T) {
	attrs := func(n int) map[string]string { return map[string]string{"x": fmt.Sprint(n), "y": "z"} }
	source := rowReuseCase{
		Named:  map[int32][]map[string]string{1: {attrs(10), attrs(11)}, 2: {attrs(12)}},
		Nested: [][][]map[string]string{{{attrs(13)}, {attrs(14), attrs(15)}}},
		Flat:   []map[string]string{attrs(16), attrs(17)},
	}
	wire := rowWire(t, &source)
	d := NewReusableDecoder()
	for i := 0; i < 64; i++ {
		shared := attrs(-1)
		tables := []map[string]string{shared, shared, shared}
		list := [][]map[string]string{tables[:1], tables[1:]}
		dst := rowReuseCase{
			Named:  map[int32][]map[string]string{1: tables[:1], 2: tables[1:]},
			Nested: [][][]map[string]string{list, list[1:]},
			Flat:   tables[1:],
		}
		n, err := d.DecodeObject(wire, &dst)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Equal(t, source, dst)
		dst.Named[1][0]["x"] = "changed"
		require.Equal(t, "13", dst.Nested[0][0][0]["x"])
		dst.Flat[0]["x"] = "also changed"
		require.Equal(t, "11", dst.Named[1][1]["x"])
		dst.Nested[0][0][0] = nil
		require.Equal(t, "12", dst.Named[2][0]["x"])
		if i%7 == 0 {
			runtime.GC()
		}
		_, err = d.DecodeObject(wire[:len(wire)-1], &dst)
		require.Error(t, err)
		n, err = d.DecodeObject(wire, &dst)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Equal(t, source, dst)
		d.Reset()
		require.Nil(t, d.stash.ranges)
	}
}

type rowReuseMaps struct {
	Tables map[int32][]map[string]string `frugal:"1,default,map<i32:list<map<string:string>>>"`
}

func TestReuseRowsStorage(t *testing.T) {
	d := NewReusableDecoder()
	var dst rowReuseMaps
	wire := rowWire(t, &rowReuseMaps{Tables: map[int32][]map[string]string{2: {{"k": "v", "one": "two"}}}})
	next := rowWire(t, &rowReuseMaps{Tables: map[int32][]map[string]string{5: {{"x": "y", "a": "b"}}}})
	n, err := d.DecodeObject(wire, &dst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	old := dst.Tables[2]
	prev := unsafe.SliceData(old)
	table := old[0]
	data := bytes.Clone(next)
	n, err = d.DecodeObject(data, &dst)
	require.NoError(t, err)
	require.Equal(t, len(next), n)
	for k := range data {
		data[k] = 0
	}
	runtime.GC()
	require.Len(t, dst.Tables, 1)
	require.Equal(t, map[string]string{"x": "y", "a": "b"}, dst.Tables[5][0])
	require.True(t, prev == unsafe.SliceData(dst.Tables[5]))
	require.True(t, *(*unsafe.Pointer)(unsafe.Pointer(&table)) == *(*unsafe.Pointer)(unsafe.Pointer(&dst.Tables[5][0])))
	n, err = d.DecodeObject(wire, &dst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, map[string]string{"k": "v", "one": "two"}, dst.Tables[2][0])
}

// The view carries spare capacity, but the decoder must not erase
// entries outside the previous value's visible prefix on a smaller read.
func TestReuseRowsHiddenTail(t *testing.T) {
	empty := &rowReuseMaps{Tables: map[int32][]map[string]string{}}
	wire := rowWire(t, empty)
	backing := []map[string]string{{"old": "row"}, {"still": "owned"}}
	dst := rowReuseMaps{Tables: map[int32][]map[string]string{1: backing[:1]}}
	d := NewReusableDecoder()
	n, err := d.DecodeObject(wire, &dst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, empty, &dst)
	require.Equal(t, map[string]string{"still": "owned"}, backing[1])
}

type rowChild struct {
	N     int32  `frugal:"1,required,i32"`
	Label string `frugal:"2,default,string"`
}

type rowPointerCase struct {
	Direct []*rowChild                   `frugal:"1,optional,list<rowChild>"`
	ByID   map[int32][]*rowChild         `frugal:"2,optional,map<i32:list<rowChild>>"`
	Nested [][]*rowChild                 `frugal:"3,optional,list<list<rowChild>>"`
	Tables map[int32][]map[string]string `frugal:"4,optional,map<i32:list<map<string:string>>>"`
}

// Harvesting *rowChild through a map or nested list can change which
// decoder the next flat list runs. Check the error and partial value at
// every cut, including after the header of the first child's first field.
func TestReuseRowsPartial(t *testing.T) {
	list := []*rowChild{{1, "a"}, {2, "bb"}, {3, "ccc"}}
	input := rowWire(t, &rowPointerCase{Direct: list})
	d := NewReusableDecoder()
	for _, warm := range []rowPointerCase{
		{ByID: map[int32][]*rowChild{1: list}},
		{Nested: [][]*rowChild{list}},
		{Tables: map[int32][]map[string]string{1: {{"k": "v"}}}},
	} {
		pre := rowWire(t, &warm)
		for i := 0; i < len(input); i++ {
			var dst, fresh rowPointerCase
			d.Reset()
			n, err := d.DecodeObject(pre, &dst)
			require.NoError(t, err)
			require.Equal(t, len(pre), n)
			expected, wantErr := d.DecodeObject(input[:i], &fresh)
			require.Error(t, wantErr)
			n, err = d.DecodeObject(input[:i], &dst)
			require.Equal(t, expected, n, "cut %d", i)
			require.EqualError(t, err, wantErr.Error(), "cut %d", i)
			require.Equal(t, fresh, dst, "cut %d", i)
		}
	}
}

func TestReuseRowsBound(t *testing.T) {
	old := make([]map[string]string, maxStashStructs+1)
	old[0] = map[string]string{"untouched": "too large"}
	dst := rowReuseMaps{Tables: map[int32][]map[string]string{1: old}}
	src := &rowReuseMaps{Tables: map[int32][]map[string]string{1: {{"key": "new"}}}}
	wire := rowWire(t, src)
	d := NewReusableDecoder()
	n, err := d.DecodeObject(wire, &dst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, src, &dst)
	require.Equal(t, map[string]string{"untouched": "too large"}, old[0])
	require.False(t, unsafe.SliceData(old) == unsafe.SliceData(dst.Tables[1]))
	require.Zero(t, d.stash.totalSlices)
	require.Zero(t, d.stash.totalMaps)
	require.Zero(t, d.stash.totalStructs)
}

func TestReuseRowsNestedStorage(t *testing.T) {
	src := &rowReuseCase{Named: map[int32][]map[string]string{}, Nested: [][][]map[string]string{{{{"a": "b"}}}}, Flat: []map[string]string{}}
	wire := rowWire(t, src)
	d := NewReusableDecoder()
	var dst rowReuseCase
	n, err := d.DecodeObject(wire, &dst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	prev := dst.Nested[0][0][0]
	inner := unsafe.SliceData(dst.Nested[0][0])
	middle := unsafe.SliceData(dst.Nested[0])
	outer := unsafe.SliceData(dst.Nested)
	prev["stale"] = "must disappear"
	n, err = d.DecodeObject(wire, &dst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, src, &dst)
	require.True(t, outer == unsafe.SliceData(dst.Nested))
	require.True(t, middle == unsafe.SliceData(dst.Nested[0]))
	require.True(t, inner == unsafe.SliceData(dst.Nested[0][0]))
	require.True(t, *(*unsafe.Pointer)(unsafe.Pointer(&prev)) == *(*unsafe.Pointer)(unsafe.Pointer(&dst.Nested[0][0][0])))
}

// The budget counts visits, including empty values. Keep the outer map
// and recover a bounded subset of its rows at the 256/257 boundary.
func TestReuseRowsOuterLimit(t *testing.T) {
	for _, n := range []int{maxStashMaps - 1, maxStashMaps, maxStashMaps + 1, 2*maxStashMaps + 1} {
		src := rowReuseMaps{Tables: make(map[int32][]map[string]string, n)}
		for i := 0; i < n; i++ {
			src.Tables[int32(i)] = []map[string]string{{"a": fmt.Sprint(i), "b": "c"}}
		}
		d := NewReusableDecoder()
		wire := rowWire(t, &src)
		var dst rowReuseMaps
		_, err := d.DecodeObject(wire, &dst)
		require.NoError(t, err)
		old := dst.Tables
		rows := make(map[*map[string]string]bool, n)
		for _, v := range old {
			rows[unsafe.SliceData(v)] = true
		}
		count, err := d.DecodeObject(wire, &dst)
		require.NoError(t, err)
		require.Equal(t, len(wire), count)
		require.Equal(t, src, dst)
		require.True(t, *(*unsafe.Pointer)(unsafe.Pointer(&old)) == *(*unsafe.Pointer)(unsafe.Pointer(&dst.Tables)))
		same := 0
		for _, v := range dst.Tables {
			if rows[unsafe.SliceData(v)] {
				same++
			}
		}
		require.Greater(t, same, 0)
		require.LessOrEqual(t, same, maxStashSlices)
	}
}

func TestReuseRowsDropLargeTable(t *testing.T) {
	large := make(map[string]string, maxRowMapEntries+1)
	for i := 0; i <= maxRowMapEntries; i++ {
		large[fmt.Sprint(i)] = "discarded"
	}
	dst := rowReuseMaps{Tables: map[int32][]map[string]string{1: {large}}}
	src := rowReuseMaps{Tables: map[int32][]map[string]string{1: {{"a": "b", "c": "d"}}}}
	d := NewReusableDecoder()
	wire := rowWire(t, &src)
	n, err := d.DecodeObject(wire, &dst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, src, dst)
	require.Len(t, large, maxRowMapEntries+1)
	require.False(t, *(*unsafe.Pointer)(unsafe.Pointer(&large)) == *(*unsafe.Pointer)(unsafe.Pointer(&dst.Tables[1][0])))
}

func TestReuseRowsRetireShrunkTables(t *testing.T) {
	src := rowReuseMaps{Tables: map[int32][]map[string]string{1: {{"a": "b", "c": "d"}}}}
	wire := rowWire(t, &src)
	for _, fill := range []bool{false, true} {
		old := make(map[string]string, 8192)
		if fill {
			for i := 0; i < 8192; i++ {
				old[fmt.Sprint(i)] = "v"
			}
			for k := range old {
				delete(old, k)
			}
		}
		old["a"], old["c"] = "b", "d"
		dst := rowReuseMaps{Tables: map[int32][]map[string]string{1: {old}}}
		d := NewReusableDecoder()
		for i := 0; i < rowMapRenewalPeriod+4; i++ {
			n, err := d.DecodeObject(wire, &dst)
			require.NoError(t, err)
			require.Equal(t, len(wire), n)
			require.Equal(t, src, dst)
			same := *(*unsafe.Pointer)(unsafe.Pointer(&old)) == *(*unsafe.Pointer)(unsafe.Pointer(&dst.Tables[1][0]))
			if i == 0 {
				require.True(t, same)
			}
			if i >= rowMapRenewalPeriod-1 {
				require.False(t, same)
			}
		}
		runtime.KeepAlive(old)
	}
}

// A value with cap == len == 1 may keep a much larger backing array
// alive. An individual pointer may keep an entire []T alive as well.
func TestReuseRowsDropHiddenStorage(t *testing.T) {
	input := leafI32Group{Rows: map[int32][]*leafRow{7: {{42, "v", 3}}}}
	wire := rowWire(t, &input)
	var dst leafI32Group
	d := NewReusableDecoder()
	for _, start := range []int{0, 1, 3, 7, 8, 29, 62, 63, 127} {
		for i := 0; i < start; i++ {
			_, err := d.DecodeObject(wire, &dst)
			require.NoError(t, err)
		}
		backing := make([]leafRow, 8192)
		pointers := make([]*leafRow, len(backing))
		pointers[0] = &backing[4096]
		pointers[4097] = &backing[8191]
		backing[8191].Text = "tail"
		dst.Rows = map[int32][]*leafRow{7: pointers[:1:1]}
		for i := 0; i < rowMapRenewalPeriod; i++ {
			n, err := d.DecodeObject(wire, &dst)
			require.NoError(t, err)
			require.Equal(t, len(wire), n)
			require.Equal(t, input, dst)
		}
		require.NotSame(t, &backing[4096], dst.Rows[7][0])
		require.False(t, unsafe.SliceData(pointers) == unsafe.SliceData(dst.Rows[7]))
		require.Same(t, &backing[8191], pointers[4097])
		require.Equal(t, "tail", backing[8191].Text)
	}
	runtime.KeepAlive(dst)
}

func TestReuseRowsInterleave(t *testing.T) {
	src := rowReuseMaps{Tables: map[int32][]map[string]string{2: {{"x": "1", "y": "2"}}}}
	wire := rowWire(t, &src)
	for _, width := range []int{1, 2, 8, 64, 65, 67, 128, 131} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			dst := make([]rowReuseMaps, width)
			old := make([]map[string]string, width)
			buffers := make([][]map[string]string, width)
			d := NewReusableDecoder()
			for i := range dst {
				old[i] = make(map[string]string, 512)
				old[i]["x"] = "old"
				backing := make([]map[string]string, 256)
				backing[0] = old[i]
				backing[255] = map[string]string{"tail": "intact"}
				buffers[i] = backing
				dst[i].Tables = map[int32][]map[string]string{2: backing[:1:1]}
			}
			for k := 0; k < rowMapRenewalPeriod; k++ {
				for i := range dst {
					n, err := d.DecodeObject(wire, &dst[i])
					if err != nil || n != len(wire) || len(dst[i].Tables[2]) != 1 || dst[i].Tables[2][0]["x"] != "1" || dst[i].Tables[2][0]["y"] != "2" {
						t.Fatalf("target %d pass %d failed at %d: %v", i, k, n, err)
					}
				}
			}
			for i := range dst {
				row := dst[i].Tables[2]
				require.False(t, unsafe.SliceData(row) == unsafe.SliceData(buffers[i]))
				require.NotEqual(t, reflect.ValueOf(old[i]).Pointer(), reflect.ValueOf(row[0]).Pointer())
				require.Equal(t, "intact", buffers[i][255]["tail"])
			}
			runtime.KeepAlive(old)
		})
	}
}

func TestReuseRowsRootSlot(t *testing.T) {
	d := NewReusableDecoder()
	dst := new(rowReuseMaps)
	s := &d.stash
	s.nextGen()
	addr := unsafe.Pointer(dst)
	h := (uintptr(addr) >> 4) ^ (uintptr(addr) >> 13)
	slot := &s.seen[h&(seenTableSize-1)]
	slot.ptr, slot.gen, slot.rowPhase = uintptr(addr)^1, 1, 7
	s.nextGen()
	s.markRoot(addr, 0)
	require.True(t, s.renewStorage(addr))
	require.False(t, s.markSeen(addr))
	require.Equal(t, uint8(1), slot.rowPhase)
	s.gen = ^uint32(0)
	s.nextGen()
	s.markRoot(addr, 0)
	require.Equal(t, uint8(1), slot.rowPhase)
	require.False(t, s.renewStorage(addr))
	runtime.KeepAlive(dst)
}

func TestReuseRowsInputSize(t *testing.T) {
	s := new(reuseStash)
	var roots [2][32]byte
	mark := func(i, size int) bool {
		s.nextGen()
		s.markRoot(unsafe.Pointer(&roots[i]), size)
		return s.renewGroup == renewEveryGroup
	}
	require.False(t, mark(0, 400))
	require.False(t, mark(1, 401))
	require.False(t, mark(0, 200)) // exactly half
	require.True(t, mark(1, 200))
	require.False(t, mark(1, 200)) // reuse resumes on the next visit
	require.False(t, mark(0, 1<<20))
	require.False(t, mark(0, 1<<15)) // both sizes are above half the hint range
	require.False(t, mark(0, 1<<20))
	require.True(t, mark(0, (1<<15)-1)) // saturate instead of wrapping to zero
	runtime.KeepAlive(&roots)
}

func TestReuseRowsShrink(t *testing.T) {
	type nestedRows struct {
		Nested [][][]map[string]string `frugal:"2,default,list<list<list<map<string:string>>>>"`
	}
	long := string(bytes.Repeat([]byte("x"), 512))
	for _, tc := range []struct {
		name              string
		large, small, dst any
	}{
		{"tables",
			&rowReuseMaps{Tables: map[int32][]map[string]string{1: {{"big": long}}}},
			&rowReuseMaps{Tables: map[int32][]map[string]string{2: {{"k": "v"}}}},
			new(rowReuseMaps)},
		{"nested",
			&nestedRows{Nested: [][][]map[string]string{{{{"big": long}}}}},
			&nestedRows{Nested: [][][]map[string]string{{{{"k": "v"}}}}},
			new(nestedRows)},
		{"leaf",
			&leafI32Group{Rows: map[int32][]*leafRow{1: {{1, long, 1}}}, Tail: 7},
			&leafI32Group{Rows: map[int32][]*leafRow{2: {{2, "v", 2}}}},
			new(leafI32Group)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := NewReusableDecoder()
			large, small := rowWire(t, tc.large), rowWire(t, tc.small)
			require.Greater(t, len(large), 2*len(small))
			read := func(wire []byte, expected any) {
				t.Helper()
				n, err := d.DecodeObject(wire, tc.dst)
				require.NoError(t, err)
				require.Equal(t, len(wire), n)
				require.Equal(t, expected, tc.dst)
			}
			read(large, tc.large)
			read(small, tc.small)
			// No slice bucket was even created for the old rows.
			require.Nil(t, d.stash.slices)
			read(small, tc.small)
			require.NotEmpty(t, d.stash.slices)
			read(large, tc.large)
			_, err := d.DecodeObject(small[:len(small)-1], tc.dst)
			require.Error(t, err)
			n, err := d.DecodeObject(append(bytes.Clone(small), large...), tc.dst)
			require.NoError(t, err)
			require.Equal(t, len(small), n)
			require.Equal(t, tc.small, tc.dst)
		})
	}
}
