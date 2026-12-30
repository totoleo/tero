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
	"encoding/binary"
	"strings"
	"testing"
)

func TestDenseTagDispatch(t *testing.T) {
	type record struct {
		Label    string `frugal:"65535,default,string"`
		Count    int32  `frugal:"65532,required,i32"`
		Optional int16  `frugal:"65533,default,i16"`
	}
	// Arrive out of order, skip a hole and a wrong tag, then overwrite.
	wire := []byte{
		11, 255, 255, 0, 0, 0, 2, 'o', 'k',
		8, 255, 254, 0, 0, 0, 12,
		6, 255, 252, 0, 9,
		6, 255, 253, 255, 253,
		8, 255, 252, 0, 0, 0, 5,
		8, 255, 252, 0, 0, 0, 7,
		0, 8, 0, 1,
	}
	var dst record
	n, err := DecodeObject(wire, &dst)
	if err != nil || n != len(wire)-3 || dst.Label != "ok" || dst.Count != 7 || dst.Optional != -3 {
		t.Fatalf("decoded %+v at %d: %v", dst, n, err)
	}
	short := append([]byte(nil), wire[:26]...)
	short = append(short, 0)
	dst.Count = 42
	n, err = DecodeObject(short, &dst)
	if err == nil || !strings.Contains(err.Error(), "missing required field 65532") || n != len(short) || dst.Count != 42 {
		t.Fatalf("wrong tag satisfied a required field or wrote Count: %+v at %d, %v", dst, n, err)
	}
}
func TestDenseTagDispatchProof(t *testing.T) {
	ir := &decIR{ins: []decInstr{
		{op: dStructReadHdr, to: 8}, {op: dDenseSwitch, sw: []int{-1, 4, 6}},
		{op: dSkipField}, {op: dGoto, to: 0},
		{op: dCheckTag, uv: 8, to: 2}, {op: dGoto, to: 8},
		{op: dCheckTag, uv: 6, to: 2}, {op: dScalarAt},
		{op: dHalt},
	}}
	if !ir.canCombineTags(1) || ir.checkedBody(4) != 8 || ir.checkedBody(6) != 7 {
		t.Fatal("unexpected field target")
	}
	for _, bad := range []decInstr{{op: dCheckTag, uv: 8, to: 3}, {op: dCheckTag, uv: 0, to: 2}, {op: dGoto, to: 2}} {
		ir.ins[4] = bad
		if ir.canCombineTags(1) {
			t.Fatal("accepted invalid dispatch target", bad)
		}
	}
}

func TestSparseCombinedHeaderAllIDs(t *testing.T) {
	type record struct {
		A int32 `frugal:"1,default,i32"`
		B int32 `frugal:"5,default,i32"`
		C int32 `frugal:"255,default,i32"`
	}
	b := []byte{8, 0, 0, 0, 0, 0, 42, 0}
	for id := 0; id <= 65535; id++ {
		binary.BigEndian.PutUint16(b[1:], uint16(id))
		var want, dst record
		switch id {
		case 1:
			want.A = 42
		case 5:
			want.B = 42
		case 255:
			want.C = 42
		}
		if n, e := DecodeObject(b, &dst); e != nil || n != len(b) || dst != want {
			t.Fatalf("id %d gave %+v at %d: %v", id, dst, n, e)
		}
	}
	b[0] = 6
	for _, id := range []uint16{1, 5, 255} {
		binary.BigEndian.PutUint16(b[1:], id)
		var dst record
		if n, e := DecodeObject(b[:6], &dst); e != nil || n != 6 || dst != (record{}) {
			t.Fatalf("wrong type id %d gave %+v at %d: %v", id, dst, n, e)
		}
	}
}
