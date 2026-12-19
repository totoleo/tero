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
	"runtime"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
)

type rowReuseChild struct {
	N      int32             `frugal:"1,default,i32"`
	Labels map[string]string `frugal:"2,optional,map<string:string>"`
	Title  *string           `frugal:"3,optional,string"`
}
type rowReuseCase struct {
	ByID   map[int32][]*rowReuseChild    `frugal:"1,default,map<i32:list<rowReuseChild>>"`
	ByLong map[int64][]*rowReuseChild    `frugal:"2,default,map<i64:list<rowReuseChild>>"`
	ByKey  map[string][]*rowReuseChild   `frugal:"3,default,map<string:list<rowReuseChild>>"`
	Named  map[int32][]map[string]string `frugal:"4,default,map<i32:list<map<string:string>>>"`
	Nested [][][]map[string]string       `frugal:"5,default,list<list<list<map<string:string>>>>"`
	Values []rowReuseChild               `frugal:"6,default,list<rowReuseChild>"`
	Leaf   [][]*rowReuseChild            `frugal:"7,default,list<list<rowReuseChild>>"`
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
	child := func(n int32) *rowReuseChild { return &rowReuseChild{N: n} }
	attrs := func(n int) map[string]string { return map[string]string{"x": fmt.Sprint(n), "y": "z"} }
	source := rowReuseCase{
		ByID:   map[int32][]*rowReuseChild{1: {child(1), child(2)}, 2: {child(3), child(4)}},
		ByLong: map[int64][]*rowReuseChild{1: {child(5), child(6)}},
		ByKey:  map[string][]*rowReuseChild{"r": {child(7), child(8)}},
		Named:  map[int32][]map[string]string{1: {attrs(10), attrs(11)}, 2: {attrs(12)}},
		Nested: [][][]map[string]string{{{attrs(13)}, {attrs(14), attrs(15)}}},
		Values: []rowReuseChild{{N: 16}, {N: 17}, {N: 18}},
		Leaf:   [][]*rowReuseChild{{child(19), child(20)}},
	}
	wire := rowWire(t, &source)
	title := "must reset"
	d := NewReusableDecoder()
	for i := 0; i < 64; i++ {
		shared := attrs(-1)
		backing := make([]rowReuseChild, 3)
		a := &backing[1]
		*a = rowReuseChild{N: -1, Title: &title, Labels: shared}
		pointers := []*rowReuseChild{a, a, a, a}
		tables := []map[string]string{shared, shared, shared}
		list := [][]map[string]string{tables[:1], tables[1:]}
		dst := rowReuseCase{
			ByID:   map[int32][]*rowReuseChild{1: pointers[:2], 2: pointers[1:3]},
			ByLong: map[int64][]*rowReuseChild{1: pointers[:2]},
			ByKey:  map[string][]*rowReuseChild{"r": pointers[1:]},
			Named:  map[int32][]map[string]string{1: tables[:1], 2: tables[1:]},
			Nested: [][][]map[string]string{list, list[1:]},
			Values: backing, Leaf: [][]*rowReuseChild{pointers[1:]},
		}
		n, err := d.DecodeObject(wire, &dst)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Equal(t, source, dst)
		dst.Named[1][0]["x"] = "changed"
		require.Equal(t, "13", dst.Nested[0][0][0]["x"])
		dst.ByID[1][0].N = -1
		require.Equal(t, int32(17), dst.Values[1].N)
		dst.ByID[1][1] = nil
		require.Equal(t, int32(3), dst.ByID[2][0].N)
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
