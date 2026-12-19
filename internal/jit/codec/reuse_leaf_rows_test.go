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

type leafRow struct {
	ID   int32   `frugal:"1,required,i32"`
	Text string  `frugal:"2,default,string"`
	V    float64 `frugal:"4,default,double"`
}
type leafI32Group struct {
	Rows map[int32][]*leafRow `frugal:"1,default,map<i32:list<leafRow>>"`
	Tail int64                `frugal:"3,default,i64"`
}
type leafI64Group struct {
	Rows map[int64][]*leafRow `frugal:"1,default,map<i64:list<leafRow>>"`
}
type leafTextGroup struct {
	Rows map[string][]*leafRow `frugal:"1,default,map<string:list<leafRow>>"`
}
type leafLocal struct {
	ID      int32 `frugal:"1,required,i32"`
	Private string
}
type leafLocalGroup struct {
	Rows map[int32][]*leafLocal `frugal:"1,default,map<i32:list<leafLocal>>"`
}
type leafInit struct {
	ID      int32 `frugal:"1,required,i32"`
	Default int64 `frugal:"2,default,i64"`
}

func (s *leafInit) InitDefault() { s.Default = 778 }

type leafInitGroup struct {
	Rows map[int32][]*leafInit `frugal:"1,default,map<i32:list<leafInit>>"`
}

func TestReuseLeafRowsReplace(t *testing.T) {
	d := NewReusableDecoder()
	row := []*leafRow{{9, "a", 7.25}, {10, "new", 88}}
	var a leafI32Group
	var b leafI64Group
	var c leafTextGroup
	for _, e := range []struct {
		in, dst any
		access  func() []*leafRow
	}{
		{&leafI32Group{Rows: map[int32][]*leafRow{-7: row}, Tail: 5}, &a, func() []*leafRow { return a.Rows[-7] }},
		{&leafI64Group{Rows: map[int64][]*leafRow{1 << 48: row}}, &b, func() []*leafRow { return b.Rows[1<<48] }},
		{&leafTextGroup{Rows: map[string][]*leafRow{"key": row}}, &c, func() []*leafRow { return c.Rows["key"] }},
	} {
		wire := rowWire(t, e.in)
		n, err := d.DecodeObject(wire, e.dst)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		old := e.access()
		require.Len(t, old, 2)
		first, second := old[0], old[1]
		*first = leafRow{7, "old", -8}
		*second = leafRow{8, "another", 66}
		buf := bytes.Clone(wire)
		n, err = d.DecodeObject(buf, e.dst)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		for i := range buf {
			buf[i] = 0
		}
		runtime.GC()
		require.Equal(t, e.in, e.dst)
		now := e.access()
		require.True(t, unsafe.SliceData(old) == unsafe.SliceData(now))
		require.Same(t, first, now[0])
		require.Same(t, second, now[1])
		require.Zero(t, d.stash.totalSlices)
		require.Zero(t, d.stash.totalStructs)
	}
	// Changing root types must not lend old pointers to another target.
	require.NotSame(t, a.Rows[-7][0], b.Rows[1<<48][0])
	require.NotSame(t, b.Rows[1<<48][0], c.Rows["key"][0])
}

func TestReuseLeafRowsSparse(t *testing.T) {
	// A single row with only field 1. In contrast to the preceding
	// message, neither the string nor the double is present.
	wire := []byte{13, 0, 1, 8, 15, 0, 0, 0, 1, 0, 0, 0, 5, 12, 0, 0, 0, 1, 8, 0, 1, 0, 0, 0, 42, 0, 0}
	d := NewReusableDecoder()
	old := &leafRow{17, "stale", 33}
	stale := &leafRow{12, "outside", 2}
	storage := []*leafRow{old, {7, "remove", 5}, stale}
	out := leafI32Group{Rows: map[int32][]*leafRow{-1: storage[:2]}, Tail: 100}
	n, err := d.DecodeObject(wire, &out)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, leafI32Group{Rows: map[int32][]*leafRow{5: {{ID: 42}}}}, out)
	require.Same(t, old, out.Rows[5][0])
	require.Nil(t, storage[1])
	require.Same(t, stale, storage[2])
	require.Equal(t, leafRow{12, "outside", 2}, *stale)

	local := leafLocalGroup{Rows: map[int32][]*leafLocal{3: {{1, "cannot escape"}}}}
	n, err = d.DecodeObject(wire, &local)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, leafLocalGroup{Rows: map[int32][]*leafLocal{5: {{ID: 42}}}}, local)
	initial := &leafInit{1, 7}
	initDst := leafInitGroup{Rows: map[int32][]*leafInit{1: {initial}}}
	n, err = d.DecodeObject(wire, &initDst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.NotSame(t, initial, initDst.Rows[5][0])
	require.Equal(t, leafInit{42, 778}, *initDst.Rows[5][0])
}

func TestReuseLeafRowsAlias(t *testing.T) {
	src := leafI32Group{Rows: map[int32][]*leafRow{}}
	for j := int32(0); j < 6; j++ {
		src.Rows[j] = []*leafRow{{j, fmt.Sprint(j), float64(j)}, {j + 20, "second", 55}}
	}
	wire := rowWire(t, &src)
	d := NewReusableDecoder()
	for k := 0; k < 64; k++ {
		old := &leafRow{-1, "same", 666}
		side := &leafRow{22, "side", 777}
		slots := []*leafRow{old, old, nil, old, old, nil, old, side}
		dst := leafI32Group{Rows: map[int32][]*leafRow{0: slots[:2], 1: slots[1:3], 2: slots[2:4], 3: slots[3:5], 4: slots[4:6], 5: slots[5:7]}}
		n, err := d.DecodeObject(wire, &dst)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Equal(t, src, dst)
		require.Same(t, side, slots[7])
		require.Equal(t, leafRow{22, "side", 777}, *side)
		dst.Rows[1][0].Text = "changed"
		dst.Rows[0][1] = nil
		require.Equal(t, src.Rows[2], dst.Rows[2])
		require.Equal(t, src.Rows[1][1], dst.Rows[1][1])
		if k%8 == 0 {
			runtime.GC()
		}
	}
}

// Every truncated prefix must preserve the cursor, error and partially
// decoded destination, including after a previous successful message.
func TestReuseLeafRowsRecovery(t *testing.T) {
	src := leafI32Group{Rows: map[int32][]*leafRow{-7: {{1, "abc", 7}, {2, "def", 1.25}}}, Tail: 441}
	wire := rowWire(t, &src)
	d := NewReusableDecoder()
	var dst leafI32Group
	for i := 0; i < len(wire); i++ {
		var fresh leafI32Group
		want, fail := d.DecodeObject(wire[:i], &fresh)
		require.Error(t, fail)
		_, err := d.DecodeObject(wire, &dst)
		require.NoError(t, err)
		n, err := d.DecodeObject(wire[:i], &dst)
		require.EqualError(t, err, fail.Error(), "prefix %d", i)
		require.Equal(t, want, n)
		require.True(t, reflect.DeepEqual(fresh, dst), "prefix %d", i)
		n, err = d.DecodeObject(wire, &dst)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Equal(t, src, dst)
	}
}

// The ordinary i32 path skips the list header after validating it.
// Compare every truncated prefix with the general reusable row reader.
func TestMapListFreshRows(t *testing.T) {
	src := leafI32Group{Rows: map[int32][]*leafRow{
		-1: {}, 0: {{ID: 1, Text: "a"}}, 7: {{2, "bc", 1.25}, {3, "def", 1.5}, {4, "g", 3}},
	}, Tail: 441}
	wire := rowWire(t, &src)
	d := NewReusableDecoder()
	for i := range wire {
		var ordinary, other leafI32Group
		expected, fail := d.DecodeObject(wire[:i], &other)
		require.Error(t, fail)
		n, err := DecodeObject(wire[:i], &ordinary)
		require.EqualError(t, err, fail.Error(), "cut %d", i)
		require.Equal(t, expected, n, "cut %d", i)
		require.Equal(t, other, ordinary, "cut %d", i)
	}
	var keep leafI32Group
	n, err := DecodeObject(wire, &keep)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, src, keep)
	for i := 0; i < 64; i++ {
		var fresh leafI32Group
		_, err = DecodeObject(wire, &fresh)
		require.NoError(t, err)
		fresh.Rows[0][0].Text = "changed"
		fresh.Rows[7][1] = nil
	}
	for i := range wire {
		wire[i] = 0
	}
	runtime.GC()
	require.Equal(t, src, keep)
}
