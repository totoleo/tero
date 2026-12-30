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

// Assert the first VM exit, not just the wire result: a permanently
// disabled optimization would otherwise also pass all round-trip tests.
func TestStringMapNativeExit(t *testing.T) {
	if runtime.Version() != "go1.26.12" && runtime.Version() != "go1.27.5" {
		require.Nil(t, emitStringMapX64)
		return
	}
	require.True(t, probeStringGroup())
	require.NotNil(t, emitStringMapX64)
	type message struct {
		M map[string]string `frugal:"1,default,map<string:string>"`
	}
	typ := reflect.TypeOf(message{})
	prog, err := resolveEncoder(rtypeKey(typ), typ, opts.GetDefaultOptions())
	require.NoError(t, err)
	budget := int64(vm.DefaultLoopBudget)
	var remaining int64
	first := func(m map[string]string, buf []byte, writer bool) (int, int) {
		// Enter may grow the stack. WP cannot track a relocated source.
		holder := newDirectWord(unsafe.Pointer(&message{m}))
		var ctx vm.EncodeCtx
		ctx.WP = uintptr(*holder)
		ctx.StackCap = vm.EncInlineStackCap
		ctx.LoopBudget = budget
		ctx.BufPtr = unsafe.Pointer(unsafe.SliceData(buf))
		ctx.BufLen = int64(len(buf))
		if writer {
			ctx.HasNoCopy = 1
		}
		exit := vm.Enter(prog.entryPC, unsafe.Pointer(&ctx))
		runtime.KeepAlive(holder)
		runtime.KeepAlive(buf)
		remaining = ctx.LoopBudget
		return exit, int(ctx.Pos)
	}
	fallback := func(m map[string]string, buf []byte, writer bool) {
		before := append([]byte(nil), buf...)
		exit, pos := first(m, buf, writer)
		require.Equal(t, vm.ExitEncodeMap, exit)
		require.Equal(t, 3, pos)
		require.Equal(t, budget, remaining)
		require.Equal(t, before[3:], buf[3:], "partial write before exit")
	}
	m := make(map[string]string)
	for i := 0; i < 8; i++ {
		m[strings.Repeat("k", i)] = strings.Repeat("v", i*i)
		size := 10
		for k, v := range m {
			size += 8 + len(k) + len(v)
		}
		exit, n := first(m, nil, false)
		require.Equal(t, vm.ExitDone, exit)
		require.Equal(t, size, n)
		buf := make([]byte, size)
		exit, n = first(m, buf, false)
		require.Equal(t, vm.ExitDone, exit)
		require.Equal(t, size, n)
		var got message
		consumed, err := DecodeObject(buf, &got)
		require.NoError(t, err)
		require.Equal(t, size, consumed)
		require.Equal(t, m, got.M)
		fallback(m, bytes.Repeat([]byte{0xcc}, size-2), false)
		fallback(m, make([]byte, size), true)
	}
	delete(m, "kk")
	fallback(m, make([]byte, 1024), false)
	m["kk"] = "back"
	m["ninth"] = "overflow"
	delete(m, "ninth")
	fallback(m, make([]byte, 1024), false)
	clear(m)
	fallback(m, make([]byte, 1024), false)
	fallback(map[string]string{"k": strings.Repeat("v", 4096)}, make([]byte, 8192), false)
	buf := bytes.Repeat([]byte{'z'}, 128)
	alias := unsafe.String(&buf[10], 18)
	fallback(map[string]string{"k": alias}, buf, false)

	// The map occupies 6 bytes + two 4-byte lengths + key and value.
	// A 256-byte map fits in two units with one reserved for eListNext.
	budget = 2
	limit := map[string]string{"k": strings.Repeat("v", 241)}
	exit, _ := first(limit, make([]byte, 512), false)
	require.Equal(t, vm.ExitDone, exit)
	require.Equal(t, int64(1), remaining)
	limit["k"] += "x"
	fallback(limit, make([]byte, 512), false)
	budget = 1
	fallback(map[string]string{"": ""}, make([]byte, 64), false)

	// Two units per row (one map, one list advance). Check the
	// first yield and that the normal Go driver resumes correctly.
	type batch struct {
		Rows []*message `frugal:"1,default,list<message>"`
	}
	rows := &batch{}
	for i := 0; i < vm.DefaultLoopBudget/2+1; i++ {
		rows.Rows = append(rows.Rows, &message{map[string]string{"k": "v"}})
	}
	typ = reflect.TypeOf(batch{})
	prog, err = resolveEncoder(rtypeKey(typ), typ, opts.GetDefaultOptions())
	require.NoError(t, err)
	buf = make([]byte, EncodedSize(rows))
	ctx := vm.EncodeCtx{
		WP:         uintptr(unsafe.Pointer(rows)),
		StackCap:   vm.EncInlineStackCap,
		LoopBudget: vm.DefaultLoopBudget,
		BufPtr:     unsafe.Pointer(unsafe.SliceData(buf)),
		BufLen:     int64(len(buf)),
	}
	exit = vm.Enter(prog.entryPC, unsafe.Pointer(&ctx))
	require.Equal(t, vm.ExitYield, exit)
	require.Zero(t, ctx.LoopBudget)
	require.Equal(t, int64(8+20*(vm.DefaultLoopBudget/2)), ctx.Pos)
	n, err := EncodeObject(buf, nil, rows)
	require.NoError(t, err)
	require.Equal(t, len(buf), n)
	var dst batch
	n, err = DecodeObject(buf, &dst)
	require.NoError(t, err)
	require.Equal(t, len(buf), n)
	require.Equal(t, rows, &dst)
}
