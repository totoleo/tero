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

package tests

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"testing"

	"github.com/cloudwego/frugal"
	freflect "github.com/cloudwego/frugal/internal/reflect"
	"github.com/stretchr/testify/require"
)

type bulkMapScalars struct {
	Flags   map[int32][]bool       `frugal:"1,default,map<i32:list<bool>>"`
	Bytes   map[int32][]int8       `frugal:"2,default,map<i32:list<byte>>"`
	Shorts  map[string][]int16     `frugal:"3,default,map<string:list<i16>>"`
	Ints    map[int32][]int32      `frugal:"4,default,map<i32:list<i32>>"`
	Longs   map[int32][]int64      `frugal:"5,default,map<i32:list<i64>>"`
	Doubles map[string][]float64   `frugal:"6,default,map<string:list<double>>"`
	Enums   map[string][]ArchEnum  `frugal:"7,default,map<string:list<ArchEnum>>"`
	Set     map[string][]int16     `frugal:"8,default,map<string:set<i16>>"`
	Nested  map[int32][][]ArchEnum `frugal:"9,default,map<i32:list<list<ArchEnum>>>"`
}

func TestBulkNestedScalars(t *testing.T) {
	dec := frugal.NewReusableDecoder()
	var reused bulkMapScalars
	for _, width := range []int{0, 1, 3, 256, 257, 1024, 1025, 7} {
		v := bulkMapScalars{
			Flags:   map[int32][]bool{-1: {true, false, true}},
			Bytes:   map[int32][]int8{1: {-128, 0, 127}},
			Shorts:  map[string][]int16{"k": make([]int16, width)},
			Ints:    map[int32][]int32{1: {math.MinInt32, 0, math.MaxInt32}},
			Longs:   map[int32][]int64{2: {math.MinInt64, 0, math.MaxInt64}},
			Doubles: map[string][]float64{"pi": {math.Pi, math.Copysign(0, -1), math.SmallestNonzeroFloat64, math.MaxFloat64}},
			Enums:   map[string][]ArchEnum{"enum": {math.MinInt32, -1, 0, math.MaxInt32}},
			Set:     map[string][]int16{"s": {-2, 5, 7}},
			Nested:  map[int32][][]ArchEnum{0: {{1, -1}, {}, {3, 4}}},
		}
		for i := range v.Shorts["k"] {
			v.Shorts["k"][i] = int16(53*i - 32000)
		}
		ref, err := freflect.Append(nil, &v)
		require.NoError(t, err)
		require.Equal(t, len(ref), frugal.EncodedSize(&v))
		// Each map has one entry. Its bytes are deterministic.
		b := make([]byte, len(ref))
		n, err := frugal.EncodeObject(b, nil, &v)
		require.NoError(t, err)
		require.Equal(t, len(ref), n)
		require.Equal(t, ref, b)
		app, err := frugal.AppendObject([]byte("hi"), &v)
		require.NoError(t, err)
		require.Equal(t, ref, app[2:])
		var got bulkMapScalars
		n, err = frugal.DecodeObject(b, &got)
		require.NoError(t, err)
		require.Equal(t, len(b), n)
		n, err = dec.DecodeObject(b, &reused)
		require.NoError(t, err)
		require.Equal(t, len(b), n)
		for i := range b {
			b[i] = 0xff
		}
		for _, out := range []*bulkMapScalars{&got, &reused} {
			require.True(t, reflect.DeepEqual(&v, out), "width=%d", width)
			require.True(t, math.Signbit(out.Doubles["pi"][1]))
			out.Shorts["k"] = append(out.Shorts["k"], 1)
			out.Nested[0][0] = append(out.Nested[0][0], 100)
			require.Equal(t, []ArchEnum{3, 4}, out.Nested[0][2])
			require.Equal(t, v.Ints, out.Ints)
		}
		if width == 3 {
			for k := 0; k < len(ref); k++ {
				_, err = frugal.DecodeObject(ref[:k], new(bulkMapScalars))
				require.Error(t, err, "truncated at %d", k)
			}
		}
	}
}

func TestBulkNestedLengths(t *testing.T) {
	type record struct {
		Enums map[int32][]ArchEnum `frugal:"1,default,map<i32:list<ArchEnum>>"`
	}
	r := &record{Enums: map[int32][]ArchEnum{7: {1, -4, 3}}}
	b, err := frugal.AppendObject(nil, r)
	require.NoError(t, err)
	for _, count := range []uint32{4, math.MaxInt32, math.MaxUint32} {
		bad := bytes.Clone(b)
		binary.BigEndian.PutUint32(bad[14:18], count)
		_, err = frugal.DecodeObject(bad, new(record))
		require.Error(t, err)
	}
}
