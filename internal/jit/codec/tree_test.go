//go:build (arm64 || amd64) && !race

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
	"runtime"
	"testing"

	"github.com/cloudwego/frugal/internal/opts"
	"github.com/cloudwego/gopkg/protocol/thrift"
	"github.com/stretchr/testify/require"
)

type arenaLeaf struct {
	ID   int64  `frugal:"1,required,i64"`
	Text string `frugal:"2,default,string"`
}

type arenaRow struct {
	A *arenaLeaf `frugal:"1,optional,arenaLeaf"`
	B *arenaLeaf `frugal:"2,optional,arenaLeaf"`
	C *arenaLeaf `frugal:"3,optional,arenaLeaf"`
	D *arenaLeaf `frugal:"4,optional,arenaLeaf"`
	E *arenaLeaf `frugal:"5,optional,arenaLeaf"`
	F *arenaLeaf `frugal:"6,optional,arenaLeaf"`
	G *arenaLeaf `frugal:"7,optional,arenaLeaf"`
	H *arenaLeaf `frugal:"8,optional,arenaLeaf"`
}

func TestDerefGroups(t *testing.T) {
	typ := reflect.TypeOf(arenaRow{})
	prog, err := resolveDecoder(rtypeKey(typ), typ, opts.GetDefaultOptions())
	require.NoError(t, err)
	require.Len(t, prog.arenaTypes, 2)
	var bits uint32
	for _, d := range prog.derefTypes {
		require.NotZero(t, d.arenaBit)
		require.Zero(t, bits&d.arenaBit)
		bits |= d.arenaBit
	}
	// Encounter a later slot first, then a duplicate, a pre-existing
	// pointer and a new pointer in another group. Missing fields survive.
	bp := thrift.BinaryProtocol{}
	var wire []byte
	for i, id := range []int16{8, 5, 8, 3, 1, 2} {
		wire = bp.AppendFieldBegin(wire, thrift.STRUCT, id)
		wire = bp.AppendFieldBegin(wire, thrift.I64, 1)
		wire = bp.AppendI64(wire, int64(i+1))
		if i < 2 {
			wire = bp.AppendFieldBegin(wire, thrift.STRING, 2)
			wire = bp.AppendString(wire, "retained")
		}
		wire = bp.AppendFieldStop(wire)
	}
	wire = bp.AppendFieldStop(wire)
	existing := &arenaLeaf{Text: "existing"}
	out := arenaRow{A: existing}
	n, err := DecodeObject(wire, &out)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Same(t, existing, out.A)
	require.Equal(t, arenaRow{
		A: &arenaLeaf{5, "existing"}, B: &arenaLeaf{ID: 6}, C: &arenaLeaf{ID: 4},
		E: &arenaLeaf{2, "retained"}, H: &arenaLeaf{3, "retained"},
	}, out)
	held := out.E
	out = arenaRow{}
	for i := range wire {
		wire[i] = 0
	}
	runtime.GC()
	require.Equal(t, &arenaLeaf{2, "retained"}, held)
}

func TestDerefSlotUsedOncePerList(t *testing.T) {
	type table struct {
		Rows []*arenaRow `frugal:"1,default,list<arenaRow>"`
	}
	v := table{}
	for i := int64(1); i <= 40; i++ {
		v.Rows = append(v.Rows, &arenaRow{A: &arenaLeaf{i, "one"}, B: &arenaLeaf{-i, "two"}, E: &arenaLeaf{i * 3, "three"}})
	}
	wire, err := AppendObject(nil, &v)
	require.NoError(t, err)
	var got table
	n, err := DecodeObject(wire, &got)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, v, got)
	for _, cut := range []int{8, 19, len(wire) - 3, len(wire) - 1} {
		n, err = DecodeObject(wire[:cut], new(table))
		require.Error(t, err)
		require.LessOrEqual(t, n, cut)
	}
}

// A full write queue forces the normal allocation exit. Both paths must
// publish previously decoded fields even when the next child is malformed.
func TestDerefPendingWritesOnError(t *testing.T) {
	bp := thrift.BinaryProtocol{}
	for _, count := range []int{1, 31, 32, 33, 96} {
		wire := bp.AppendFieldBegin(nil, thrift.STRUCT, 1)
		wire = bp.AppendFieldBegin(wire, thrift.I64, 1)
		wire = bp.AppendI64(wire, 99)
		for i := 0; i < count; i++ {
			wire = bp.AppendFieldBegin(wire, thrift.STRING, 2)
			wire = bp.AppendString(wire, "label")
		}
		wire = bp.AppendFieldStop(wire)
		wire = bp.AppendFieldBegin(wire, thrift.STRUCT, 2)
		wire = bp.AppendFieldBegin(wire, thrift.STRING, 2)
		wire = bp.AppendString(wire, "partial")
		wire = bp.AppendFieldStop(wire)
		wire = bp.AppendFieldStop(wire)
		var out arenaRow
		n, err := DecodeObject(wire, &out)
		require.ErrorContains(t, err, "missing required field 1")
		require.Equal(t, len(wire)-1, n)
		require.Equal(t, &arenaLeaf{99, "label"}, out.A)
		require.Equal(t, &arenaLeaf{0, "partial"}, out.B)
	}
}
