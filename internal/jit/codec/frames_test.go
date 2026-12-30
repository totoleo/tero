//go:build (arm64 || amd64) && !race && !appengine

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
	"strings"
	"testing"

	"github.com/cloudwego/frugal/internal/jit/vm"
	"github.com/cloudwego/frugal/internal/opts"
	"github.com/stretchr/testify/require"
)

func TestFrameSlotsRejectInvalidFlow(t *testing.T) {
	for _, ins := range [][]encInstr{
		{{op: ePop}, {op: eHalt}},
		{{op: ePush}, {op: eHalt}},
		{{op: eGoto, to: 5}},
		{{op: eIfNil, to: 2}, {op: ePush}, {op: eHalt}},
		{{op: ePush}, {op: eGoto, to: 0}},
	} {
		require.Nil(t, (&encIR{ins: ins}).frameSlots())
	}
}

// Each nested list adds a loop frame on both backends. Exercise the
// boundary in actual machine code, including a second iteration after a
// child returns from the dynamic stack.
func TestFrameSlotsCapacity(t *testing.T) {
	for _, depth := range []int{vm.EncInlineStackCap, vm.EncInlineStackCap + 1} {
		v := reflect.ValueOf("end")
		for i := 0; i < depth; i++ {
			list := reflect.MakeSlice(reflect.SliceOf(v.Type()), 1, 1)
			list.Index(0).Set(v)
			v = list
		}
		v = reflect.Append(v, v.Index(0))
		tag := "1,default," + strings.Repeat("list<", depth) + "string" + strings.Repeat(">", depth)
		typ := reflect.StructOf([]reflect.StructField{
			{Name: "Items", Type: v.Type(), Tag: reflect.StructTag(`frugal:"` + tag + `"`)},
			{Name: "Tail", Type: reflect.TypeOf(int32(0)), Tag: `frugal:"2,default,i32"`},
		})
		enc, _, err := compileEncoderIR(typ, opts.GetDefaultOptions())
		require.NoError(t, err)
		require.Equal(t, depth <= vm.EncInlineStackCap, enc.frameSlots() != nil)
		src, dst := reflect.New(typ), reflect.New(typ)
		src.Elem().Field(0).Set(v)
		src.Elem().Field(1).SetInt(77)
		buf := make([]byte, EncodedSize(src.Interface()))
		n, err := EncodeObject(buf, nil, src.Interface())
		require.NoError(t, err)
		require.Equal(t, len(buf), n)
		n, err = DecodeObject(buf, dst.Interface())
		require.NoError(t, err)
		require.Equal(t, len(buf), n)
		require.Equal(t, src.Interface(), dst.Interface())
	}
}

type frameItem struct {
	ID   int32    `frugal:"1,required,i32"`
	Code int16    `frugal:"2,required,i16"`
	Tags []string `frugal:"300,optional,list<string>"`
}

type frameMessage struct {
	Items []*frameItem `frugal:"1,required,list<frameItem>"`
	Tail  int32        `frugal:"2,required,i32"`
}

func TestFrameSlotsYield(t *testing.T) {
	src := &frameMessage{Tail: 42}
	for i := 0; i < vm.DefaultLoopBudget+3; i++ {
		src.Items = append(src.Items, &frameItem{ID: int32(i), Code: 33})
	}
	wire, err := AppendObject(nil, src)
	require.NoError(t, err)
	require.Equal(t, len(wire), EncodedSize(src))
	var dst frameMessage
	n, err := DecodeObject(wire, &dst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, src, &dst)
}

// Grow the Go stack with list and pointer frames live. The callback skips
// the zero-filled payload. Both the next row and the parent must resume
// at their own cursors, including the trailing scalar after the list.
func TestFrameSlotsWriter(t *testing.T) {
	type row struct {
		Body []byte `frugal:"1,default,binary"`
		ID   int32  `frugal:"2,default,i32"`
	}
	type message struct {
		Rows []*row `frugal:"1,default,list<row>"`
		Tail int32  `frugal:"2,default,i32"`
	}
	src := &message{Rows: []*row{{make([]byte, 4096), 17}, {[]byte("next"), 42}}, Tail: -91}
	want, err := AppendObject(nil, src)
	require.NoError(t, err)
	var buf [4200]byte
	w := new(stackGrowthWriter)
	n, err := EncodeObject(buf[:len(want)], w, src)
	require.NoError(t, err)
	require.True(t, w.called)
	require.Equal(t, len(want), n)
	for i, b := range want {
		if buf[i] != b {
			t.Fatalf("byte %d after stack growth = %x, want %x", i, buf[i], b)
		}
	}
}
