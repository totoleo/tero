//go:build linux && amd64 && gc && go1.26 && !go1.28 && !goexperiment.mapsplitgroup && !race && !asan && !msan && !appengine && !android && !purego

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
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/cloudwego/frugal/internal/jit/vm"
	"github.com/cloudwego/frugal/internal/opts"
	"github.com/stretchr/testify/require"
)

// Capture the first exit before any Go fallback. Use the normal encoder
// driver separately to check resumption from a missed list.
func TestSlotMapNativeExit(t *testing.T) {
	if runtime.Version() != "go1.26.12" && runtime.Version() != "go1.27.5" {
		require.Nil(t, emitSlotMapX64)
		return
	}
	require.True(t, probeSlotLayouts())
	require.NotNil(t, emitSlotMapX64)
	type leaf struct {
		ID     int64   `frugal:"1,default,i64"`
		Text   string  `frugal:"2,default,string"`
		Amount float64 `frugal:"3,default,double"`
	}
	type sample struct {
		Group  map[string][]*leaf `frugal:"1,default,map<string:list<leaf>>"`
		Items  map[int64]*leaf    `frugal:"2,default,map<i64:leaf>"`
		Price  map[string]int64   `frugal:"3,default,map<string:i64>"`
		Names  map[int32]string   `frugal:"4,default,map<i32:string>"`
		Labels map[int64][]string `frugal:"5,default,map<i64:list<string>>"`
		Kinds  map[testEnum]*leaf `frugal:"6,default,map<testEnum:leaf>"`
	}
	child := &leaf{1, "first", -2.5}
	src := &sample{
		map[string][]*leaf{"one": {child, child}, "two": {}},
		map[int64]*leaf{-77: child},
		map[string]int64{"x": -123},
		map[int32]string{5: "tag"},
		map[int64][]string{5: {"a", "", "x"}, 0: {}},
		map[testEnum]*leaf{-5: child},
	}
	typ := reflect.TypeOf(*src)
	prog, err := resolveEncoder(rtypeKey(typ), typ, opts.GetDefaultOptions())
	require.NoError(t, err)
	first := func(buf []byte, budget int64, writer bool) (int, int, int64) {
		ctx := vm.EncodeCtx{WP: uintptr(unsafe.Pointer(src)), StackCap: vm.EncInlineStackCap,
			BufPtr: unsafe.Pointer(unsafe.SliceData(buf)), BufLen: int64(len(buf)), LoopBudget: budget}
		if writer {
			ctx.HasNoCopy = 1
		}
		exit := vm.Enter(prog.entryPC, unsafe.Pointer(&ctx))
		runtime.KeepAlive(src)
		runtime.KeepAlive(buf)
		return exit, int(ctx.Pos), ctx.LoopBudget
	}
	exit, size, left := first(nil, vm.DefaultLoopBudget, false)
	require.Equal(t, vm.ExitDone, exit)
	require.Equal(t, int64(vm.DefaultLoopBudget-5), left)
	buf := bytes.Repeat([]byte{0xff}, size)
	exit, n, left := first(buf, vm.DefaultLoopBudget, false)
	require.Equal(t, vm.ExitDone, exit)
	require.Equal(t, size, n)
	require.Equal(t, int64(vm.DefaultLoopBudget-5-6), left)
	var got sample
	n, err = DecodeObject(buf, &got)
	require.NoError(t, err)
	require.Equal(t, size, n)
	require.Equal(t, src, &got)
	miss := func(buf []byte, budget int64, writer bool) {
		before := append([]byte(nil), buf...)
		exit, n, left := first(buf, budget, writer)
		require.Equal(t, vm.ExitEncodeMap, exit)
		require.Equal(t, 3, n)
		require.Equal(t, budget, left)
		require.Equal(t, before[3:], buf[3:])
	}
	// The first list consumes two elements and one unit of copying.
	miss(buf, 3, false)
	miss(buf, vm.DefaultLoopBudget, true)
	miss(buf[:15], vm.DefaultLoopBudget, false)
	child.Text = unsafe.String(&buf[15], 3)
	miss(buf, vm.DefaultLoopBudget, false)
	child.Text = strings.Repeat("a", 4096)
	miss(make([]byte, 1<<20), vm.DefaultLoopBudget, false)
	child.Text = "next"
	src.Group["one"][1] = nil
	miss(buf, vm.DefaultLoopBudget, false)
	src.Group["one"] = make([]*leaf, vm.DefaultLoopBudget)
	for i := range src.Group["one"] {
		src.Group["one"][i] = child
	}
	exit, _, left = first(nil, vm.DefaultLoopBudget, false)
	require.Equal(t, vm.ExitMeasureMap, exit)
	require.Equal(t, int64(vm.DefaultLoopBudget), left)
	wire, err := AppendObject(nil, src)
	require.NoError(t, err)
	got = sample{}
	n, err = DecodeObject(wire, &got)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, src, &got)
}

type slotGrandchild struct {
	Text string `frugal:"1,default,string"`
}

var slotGrandchildInitCount int

func (*slotGrandchild) InitDefault() { slotGrandchildInitCount++ }

func TestSlotMapNoEagerInit(t *testing.T) {
	type nested struct {
		Child *slotGrandchild `frugal:"1,default,slotGrandchild"`
	}
	type root struct {
		Items map[int64]*nested `frugal:"1,optional,map<i64:nested>"`
	}
	typ := reflect.TypeOf(root{})
	ir, _, err := compileEncoderIR(typ, opts.GetDefaultOptions())
	require.NoError(t, err)
	require.NotEmpty(t, ir.maps)
	_, ok := planSlotMap(ir.maps[0])
	require.False(t, ok)
	require.Equal(t, 1, EncodedSize(&root{}))
	require.Zero(t, slotGrandchildInitCount)
}
