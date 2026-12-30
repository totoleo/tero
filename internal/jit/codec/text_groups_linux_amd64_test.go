//go:build linux && amd64 && gc && !race && !asan && !msan && !appengine && !android && !purego && ((go1.20 && !go1.21) || (go1.27 && !go1.28 && goexperiment.mapsplitgroup))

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
	"strings"
	"testing"
	"unsafe"

	"github.com/cloudwego/frugal/internal/jit/vm"
	"github.com/cloudwego/frugal/internal/opts"
)

func TestTextOrderNative(t *testing.T) {
	if textPlane == 0 {
		switch runtime.Version() {
		case "go1.20.14", "go1.27.5-X:mapsplitgroup":
			t.Fatalf("probe did not select an implementation on %s", runtime.Version())
		}
		t.Skip("toolchain not selected")
	}
	t.Log("version", runtime.Version(), "layout", textPlane)
	type textEnvelope struct {
		M map[string]string `frugal:"1,default,map<string:string>"`
	}
	typ := reflect.TypeOf(textEnvelope{})
	prog, err := resolveEncoder(rtypeKey(typ), typ, opts.GetDefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if prog.sizePC == 0 {
		t.Fatal("missing short size")
	}
	first := func(v *textEnvelope, b []byte, w bool, limit int64) (int, int) {
		// Keep both addresses live across the fixed assembly trampoline.
		holder := newDirectWord(unsafe.Pointer(v))
		ctx := vm.EncodeCtx{WP: uintptr(*holder), StackCap: vm.EncInlineStackCap, LoopBudget: limit, BufPtr: unsafe.Pointer(unsafe.SliceData(b)), BufLen: int64(len(b))}
		if w {
			ctx.HasNoCopy = 1
		}
		exit := vm.Enter(prog.entryPC, unsafe.Pointer(&ctx))
		runtime.KeepAlive(holder)
		runtime.KeepAlive(b)
		return exit, int(ctx.Pos)
	}
	const stride = 16
	var keys [8]string
	for i := range keys {
		keys[i] = strings.Repeat("k", i*i)
	}
	for mask := 0; mask < 256; mask++ {
		wantOrder := uint64(0)
		count := 0
		for i := 7; i >= 0; i-- {
			if mask&(1<<i) != 0 {
				wantOrder = wantOrder*256 + uint64(8+stride*i)
				count++
			}
		}
		if liveText.offsets[mask] != wantOrder || int(liveText.counts[mask]) != count {
			t.Fatal("offset sequence", mask)
		}
		v := &textEnvelope{M: make(map[string]string, 8)}
		for i, k := range keys {
			v.M[k] = strings.Repeat(string(rune('a'+i)), []int{0, 1, 8, 31, 32, 33, 65, 257}[i])
		}
		for i, k := range keys {
			if mask&(1<<i) == 0 {
				delete(v.M, k)
			}
		}
		want := 10
		for k, val := range v.M {
			want += 8 + len(k) + len(val)
		}
		if sz := EncodedSize(v); sz != want {
			t.Fatalf("size %02x %d want %d", mask, sz, want)
		}
		if mask == 0 {
			continue
		}
		if sz := vm.Enter(prog.sizePC, unsafe.Pointer(v)); sz != want {
			t.Fatal("short", mask, sz, want)
		}
		if e, n := first(v, nil, false, vm.DefaultLoopBudget); e != vm.ExitDone || n != want {
			t.Fatal("measure", mask, e, n, want)
		}
		buf := make([]byte, want+1)
		buf[want] = 0xcc
		if e, n := first(v, buf[:want], false, vm.DefaultLoopBudget); e != vm.ExitDone || n != want || buf[want] != 0xcc {
			t.Fatal("writer", mask, e, n, want)
		}
		var got textEnvelope
		if n, err := DecodeObject(buf[:want], &got); err != nil || n != want || !reflect.DeepEqual(v.M, got.M) {
			t.Fatal("read", mask, n, err)
		}
		for mode := 0; mode < 3; mode++ {
			limit := int64(vm.DefaultLoopBudget)
			capacity := want
			if mode == 0 {
				limit = 1
			}
			if mode == 1 {
				capacity = want - 2
			}
			clearBuf := make([]byte, want)
			e, n := first(v, clearBuf[:capacity], mode == 2, limit)
			if e != vm.ExitEncodeMap || n != 3 {
				t.Fatal("miss", mask, e, n, mode)
			}
			for _, c := range clearBuf[3:] {
				if c != 0 {
					t.Fatal("miss wrote part of map", mask, mode)
				}
			}
		}
	}
	v := &textEnvelope{M: map[string]string{"v": strings.Repeat("x", 4096)}}
	if e, n := first(v, make([]byte, 8192), false, vm.DefaultLoopBudget); e != vm.ExitEncodeMap || n != 3 {
		t.Fatal("writer threshold", e, n)
	}
	for _, v := range []*textEnvelope{{M: make(map[string]string, 16)}, {M: make(map[string]string)}} {
		for i := 0; i < 9; i++ {
			v.M[string(rune('a'+i))] = "v"
		}
		for i := 0; i < 6; i++ {
			delete(v.M, string(rune('a'+i)))
		}
		// The size program folds the header AND the final STOP into its initial size.
		if e, n := first(v, nil, false, vm.DefaultLoopBudget); e != vm.ExitMeasureMap || n != 4 {
			t.Fatal("expanded", e, n)
		}
	}
	runtime.GC()
	t.Log("256 masks, 255 complete native writes and measurements, 765 uncommitted fallback checks")
}
