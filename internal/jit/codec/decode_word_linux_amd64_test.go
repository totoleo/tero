//go:build linux && amd64 && gc && !android && !race && !asan && !msan && !appengine && !purego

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
	"encoding/binary"
	"runtime"
	"testing"
	"unsafe"

	"github.com/cloudwego/frugal/internal/jit/mem"
	"github.com/cloudwego/frugal/internal/jit/vm"
	"github.com/stretchr/testify/require"
)

func unpackDecodeExit(raw int, ctx *vm.DecodeCtx) (int, uintptr, int64) {
	w := decodeWord(raw)
	return w.code(), w.resume(ctx), w.descriptor(ctx)
}

func TestDecodeWord(t *testing.T) {
	ctx := vm.DecodeCtx{ResumeOff: 11, Arg0: 77}
	for _, raw := range []int{vm.ExitDone, vm.ExitError, vm.ExitDecodeMap} {
		exit, offset, desc := unpackDecodeExit(raw, &ctx)
		require.Equal(t, raw, exit)
		require.Equal(t, uintptr(11), offset)
		require.Equal(t, int64(77), desc)
	}
	for _, offset := range []uint64{1, 127, 128, 1<<31 - 1, 1 << 31, 1<<32 - 1} {
		for _, desc := range []uint64{0, 1, 127, 128, 1 << 23, 1<<24 - 1} {
			raw := int(offset<<32 | desc<<8 | vm.ExitDerefAlloc)
			exit, off, id := unpackDecodeExit(raw, &ctx)
			require.Equal(t, vm.ExitDerefAlloc, exit)
			require.Equal(t, uintptr(offset), off)
			require.Equal(t, int64(desc), id)
		}
	}
}

func TestDecodeWordResumes(t *testing.T) {
	vals := []int64{0, 127, 128, 1 << 23, 1<<24 - 1, 1 << 24, 4}
	ir := &decIR{}
	for _, v := range vals {
		ir.emit(decInstr{op: dDecodeMap, iv: v})
	}
	ir.emit(decInstr{op: dHalt})
	current, err := emitDecoderNative(ir)
	require.NoError(t, err)
	ordinary, err := emitDecoderAMD64Mode(ir, false)
	require.NoError(t, err)
	for _, packed := range []bool{false, true} {
		code, err := emitDecoderAMD64Mode(ir, packed)
		require.NoError(t, err)
		if !packed {
			require.Equal(t, ordinary, code)
		} else {
			require.Less(t, len(code), len(ordinary))
			require.Equal(t, current, code)
		}
		start, err := mem.Load(code)
		require.NoError(t, err)
		ctx := vm.DecodeCtx{IC: 13}
		var off uintptr
		for _, v := range vals {
			ctx.Arg0, ctx.ResumeOff = -1, -1
			raw := vm.Enter(start+off, unsafe.Pointer(&ctx))
			exit, next, id := unpackDecodeExit(raw, &ctx)
			require.Equal(t, vm.ExitDecodeMap, exit)
			require.Equal(t, v, id)
			require.Greater(t, next, off)
			require.Less(t, next, uintptr(len(code)))
			if packed && v < 1<<24 {
				require.Equal(t, int64(-1), ctx.Arg0)
				require.Equal(t, int64(-1), ctx.ResumeOff)
				require.Equal(t, []byte{0x48, 0xb8}, code[next-11:next-9])
				require.Equal(t, uint64(raw), binary.LittleEndian.Uint64(code[next-9:next-1]))
			} else {
				require.Equal(t, v, ctx.Arg0)
				require.Equal(t, int64(next), ctx.ResumeOff)
			}
			off = next
		}
		require.Equal(t, vm.ExitDone, vm.Enter(start+off, unsafe.Pointer(&ctx)))
		require.Equal(t, int64(13), ctx.IC)
	}
}

func TestDecodeWordHeader(t *testing.T) {
	ir := &decIR{ins: []decInstr{{op: dStructReadHdr, to: 3}, {op: dSkipField}, {op: dGoto, to: 0}, {op: dHalt}}}
	code, err := emitDecoderNative(ir)
	require.NoError(t, err)
	start, err := mem.Load(code)
	require.NoError(t, err)
	src := bytes.Repeat([]byte{8, 0, 1}, 2)
	ctx := vm.DecodeCtx{BufPtr: uintptr(unsafe.Pointer(unsafe.SliceData(src))), BufLen: int64(len(src)), Tag: ^uint64(0)}
	var off uintptr
	for i := 0; i < 2; i++ {
		raw := vm.Enter(start+off, unsafe.Pointer(&ctx))
		exit, next, _ := unpackDecodeExit(raw, &ctx)
		require.Equal(t, vm.ExitSkipField, exit)
		require.Equal(t, uint64(8), ctx.Tag)
		require.Equal(t, int64((i+1)*3), ctx.IC)
		require.True(t, next > 0 && next < uintptr(len(code)))
		off = next
		ctx.Tag = ^uint64(0)
	}
	require.Equal(t, vm.ExitError, vm.Enter(start+off, unsafe.Pointer(&ctx)))
	require.Equal(t, int64(vm.ErrEOF), ctx.ErrCode)
	require.Equal(t, int64(len(src)), ctx.IC)
	runtime.KeepAlive(src)
}

func TestDecodeWordMasks(t *testing.T) {
	ir := &decIR{
		ins: []decInstr{{op: dAllocSlice}, {op: dListIfZero, to: 3}, {op: dScalar}, {op: dPop},
			{op: dDerefAlloc}, {op: dDerefAlloc, iv: 1}},
		derefTypes: []derefDesc{{}, {deferred: true}},
	}
	g := decGenX64{ir: ir, localTags: true, packed: true}
	require.Zero(t, g.decodeSaveMask(vm.ExitDerefAlloc, 4))
	require.Equal(t, saveDecodeWP, g.decodeSaveMask(vm.ExitDerefAlloc, 5))
	require.Zero(t, g.decodeSaveMask(vm.ExitAllocSlice, 0))
	ir.ins[1].to = 2
	require.Equal(t, saveDecodeWP, g.decodeSaveMask(vm.ExitAllocSlice, 0))
	require.Equal(t, saveDecodeTag|saveDecodeWP, g.decodeSaveMask(vm.ExitSkipField, -1))
	require.Equal(t, saveDecodeWP, g.decodeSaveMask(vm.ExitDecodeMap, -1))
	g.localTags = false
	require.Equal(t, saveDecodeTag|saveDecodeWP, g.decodeSaveMask(vm.ExitDecodeMap, -1))
	path := []decInstr{{op: dStructReadHdr, to: 5}, {op: dDenseSwitch, sw: []int{-1, 3}}, {op: dSkipField}, {op: dCheckTag, to: 2}, {op: dGoto, to: 0}, {op: dHalt}}
	// No exit is allowed on an incoming edge to the tag check.
	require.False(t, decodeLocalTags(path))
	path[2] = decInstr{op: dGoto, to: 0}
	path[3].to = 4
	require.True(t, decodeLocalTags(path))
	path[4].to = 3
	require.False(t, decodeLocalTags(path))
	path[4].to = 1
	require.False(t, decodeLocalTags(path))
	require.False(t, decodeLocalTags([]decInstr{{op: dCheckTag}}))
}

// A list carries a static descriptor and a dynamic count. A zero count
// resumes at the list check and must restore the original frame on pop.
func TestDecodeWordSlice(t *testing.T) {
	for _, id := range []int64{1<<24 - 1, 1 << 24} {
		ir := &decIR{ins: []decInstr{{op: dPush}, {op: dAllocSlice, uv: 8, iv: id}, {op: dListIfZero, to: 4}, {op: dScalar, iv: 4}, {op: dPop}, {op: dHalt}}}
		image, err := emitDecoderNative(ir)
		require.NoError(t, err)
		start, err := mem.Load(image)
		require.NoError(t, err)
		for _, count := range []uint32{0, 0x10203} {
			wire := bytes.Repeat([]byte{8}, 5)
			binary.BigEndian.PutUint32(wire[1:], count)
			ctx := vm.DecodeCtx{BufPtr: uintptr(unsafe.Pointer(unsafe.SliceData(wire))), BufLen: 5, StackCap: vm.DecInlineStackCap, Arg0: -1, Arg1: -1, ResumeOff: -1}
			status := decodeWord(vm.Enter(start, unsafe.Pointer(&ctx)))
			require.Equal(t, vm.ExitAllocSlice, status.code())
			require.Equal(t, id, status.descriptor(&ctx))
			require.Equal(t, int64(count), ctx.Arg1)
			require.Equal(t, int64(5), ctx.IC)
			require.Equal(t, int64(1), ctx.ST)
			require.Equal(t, id == 1<<24, ctx.ResumeOff > 0)
			next := status.resume(&ctx)
			require.True(t, next > 0 && next < uintptr(len(image)))
			if count == 0 {
				require.Equal(t, vm.ExitDone, vm.Enter(start+next, unsafe.Pointer(&ctx)))
				require.Zero(t, ctx.ST)
			}
			runtime.KeepAlive(wire)
		}
	}
}

// An extra exit between a header and a tag consumer disables the
// optimization for this image. Its context must still carry the tag.
func TestDecodeWordTagAcrossExit(t *testing.T) {
	ir := &decIR{ins: []decInstr{{op: dStructReadHdr, to: 3}, {op: dDecodeMap, iv: 3}, {op: dSkipField}, {op: dHalt}}}
	require.False(t, decodeLocalTags(ir.ins))
	code, err := emitDecoderNative(ir)
	require.NoError(t, err)
	start, err := mem.Load(code)
	require.NoError(t, err)
	wire := bytes.Repeat([]byte{12, 0, 3}, 1)
	ctx := vm.DecodeCtx{BufPtr: uintptr(unsafe.Pointer(unsafe.SliceData(wire))), BufLen: 3, Tag: ^uint64(0)}
	var next uintptr
	for _, expected := range []int{vm.ExitDecodeMap, vm.ExitSkipField} {
		result := decodeWord(vm.Enter(start+next, unsafe.Pointer(&ctx)))
		require.Equal(t, expected, result.code())
		require.Equal(t, uint64(12), ctx.Tag)
		next = result.resume(&ctx)
		require.True(t, next > 0 && next < uintptr(len(code)))
	}
	require.Equal(t, vm.ExitDone, vm.Enter(start+next, unsafe.Pointer(&ctx)))
	runtime.KeepAlive(wire)
}
