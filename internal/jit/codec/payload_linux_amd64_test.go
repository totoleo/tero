//go:build linux && amd64 && !android && !purego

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
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/cloudwego/frugal/internal/jit/mem"
	"github.com/cloudwego/frugal/internal/jit/vm"
	x86_64 "github.com/cloudwego/frugal/internal/jit/x64"
	"github.com/cloudwego/frugal/internal/opts"
	"github.com/stretchr/testify/require"
)

// Replace the scalar tail with a return so a disabled pair loop, or a
// premature escape to the ordinary loop, is visible to the test.
func stringPairProbe(t *testing.T, rep bool) uintptr {
	p := x86_64.DefaultArch.CreateProgram()
	defer p.Free()
	g := &encGenX64{p: p}
	done, save := g.newLabel("done"), g.newLabel("save")
	g.emitLoadCtx()
	p.MOVQ(xPtr(x86_64.R8, 0), x86_64.R10)
	p.MOVQ(xPtr(x86_64.R8, 8), x86_64.R11)
	g.emitStringPairs(done, rep)
	p.MOVL(int64(vm.ExitError), x86_64.EAX)
	p.JMP(save)
	p.Link(done)
	p.XORL(x86_64.EAX, x86_64.EAX)
	p.Link(save)
	p.MOVQ(x86_64.R11, xPtr(x86_64.R15, vm.EncOffArg0))
	p.SUBQ(xPtr(x86_64.R8, 0), x86_64.R10)
	p.MOVQ(x86_64.R10, xPtr(x86_64.R15, vm.EncOffArg1))
	g.emitSaveCtx()
	p.RET()
	pc, err := mem.Load(p.Assemble(0))
	require.NoError(t, err)
	return pc
}

func TestStringPairNative(t *testing.T) {
	type message struct {
		Names []string `frugal:"1,default,list<string>"`
	}
	ir, _, err := compileEncoderIR(reflect.TypeOf(message{}), opts.GetDefaultOptions())
	require.NoError(t, err)
	code, err := emitEncoderAMD64(ir)
	require.NoError(t, err)
	loadStore := []byte{0x62, 0xe1, 0x7f, 0xca, 0x6f, 0x0e, 0x62, 0xe1, 0x7f, 0x4a, 0x7f, 0x0f}
	require.Equal(t, hasMaskedBytes(), bytes.Contains(code, loadStore))
	if !hasMaskedBytes() {
		return
	}
	for _, rep := range []bool{false, true} {
		pc := stringPairProbe(t, rep)
		check := func(values []string, limit, committed int) {
			t.Helper()
			dst := bytes.Repeat([]byte{0xcd}, limit+65)
			want := bytes.Clone(dst)
			pos := 1
			for _, v := range values[:committed] {
				binary.BigEndian.PutUint32(want[pos:], uint32(len(v)))
				pos += 4
				pos += copy(want[pos:], v)
			}
			// WP is an integer. Keep the slice header on the heap across Enter.
			holder := newDirectWord(unsafe.Pointer(&values))
			ctx := vm.EncodeCtx{BufPtr: unsafe.Pointer(&dst[0]), BufLen: int64(limit), Pos: 1,
				WP: uintptr(*holder)}
			exit := vm.Enter(pc, unsafe.Pointer(&ctx))
			runtime.KeepAlive(holder)
			expected := vm.ExitError
			if len(values) == committed {
				expected = vm.ExitDone
			}
			if exit != expected || int(ctx.Pos) != pos || int(ctx.Arg0) != len(values)-committed ||
				int(ctx.Arg1) != 16*committed || !bytes.Equal(dst, want) {
				t.Fatalf("rep=%v lengths=%d,%d limit=%d committed=%d exit=%d pos=%d remaining=%d offset=%d",
					rep, len(values[0]), len(values[1]), limit, committed, exit, ctx.Pos, ctx.Arg0, ctx.Arg1)
			}
		}
		for a := 0; a <= 64; a++ {
			for b := 0; b <= 64; b++ {
				values := []string{strings.Repeat("a", a), strings.Repeat("b", b)}
				limit := 1 + 8 + a + b
				committed := 2
				if a == 64 || b == 64 {
					committed = 0
				}
				check(values, limit, committed)
				check(values, limit-1, 0)
			}
		}
		values := []string{"abc", "", "x", strings.Repeat("z", 63), "tail"}
		check(values, 83, 2)
		check(values, 84, 4)
		check(values[:4], 84, 4)
		values[3] += "z"
		check(values, 256, 2)
	}
}
