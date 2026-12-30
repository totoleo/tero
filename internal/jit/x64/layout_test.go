//go:build arm64 || amd64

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

package x64

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

// Both branches start long. The forward jump only fits once the second
// one has shrunk. Check references that cross the removed bytes.
func TestCodecReferences(t *testing.T) {
	const origin = 0x21b000
	p := DefaultArch.CreateProgram()
	defer p.Free()
	start, end := CreateLabel("start"), CreateLabel("end")
	p.Link(start)
	p.JZ(end)
	p.Data(bytes.Repeat([]byte{0x90}, 122))
	p.JMP(end)
	p.Data([]byte{0x90})
	p.Link(end)
	p.LEAQ(Ref(start), RDX)
	p.Delta32(start, end)
	p.Packed(end, start, 0x87654321)
	p.RET()
	code := p.Assemble(origin)
	n, err := end.Evaluate()
	if err != nil || n != origin+127 || len(code) != 147 {
		t.Fatalf("end=%d bytes=%d err=%v", n, len(code), err)
	}
	if !bytes.Equal(code[:2], []byte{0x74, 125}) || !bytes.Equal(code[124:127], []byte{0xeb, 1, 0x90}) {
		t.Fatal("bad short branches")
	}
	le := binary.LittleEndian
	if !bytes.Equal(code[127:130], []byte{0x48, 0x8d, 0x15}) || int32(le.Uint32(code[130:])) != -134 || int32(le.Uint32(code[134:])) != -127 || le.Uint64(code[138:]) != 127<<32|0x87654321 || code[146] != 0xc3 {
		t.Fatalf("bad relocation %x", code[127:])
	}
}

func TestCodecImmediateAndAddress(t *testing.T) {
	p := DefaultArch.CreateProgram()
	defer p.Free()
	p.MOVQ(RDI, R15)
	p.MOVQ(int64(-1), RAX)
	p.MOVQ(int64(math.MaxInt32)+1, RAX)
	p.MOVQ(Ptr(R13, 0), R8)
	p.MOVDQU(XMM0, Sib(R8, R9, 1, 8))
	p.MOVZBL(R11b, EDX)
	p.CMPQ(-128, RAX)
	p.CMPQ(128, RAX)
	p.ROLW(8, R11w)
	p.MOVL(int64(-1), ECX)
	p.RET()
	want := "4989ff" + "48c7c0ffffffff" + "48b80000008000000000" + "4d8b4500" + "f3430f7f440808" + "410fb6d3" + "4883f880" + "483d80000000" + "6641c1c308" + "b9ffffffff" + "c3"
	if got := fmt.Sprintf("%x", p.Assemble(0)); got != want {
		t.Fatalf("emitted %s want %s", got, want)
	}
}

func TestCodecRejectsInvalidInputs(t *testing.T) {
	cases := []struct {
		name string
		fn   func(*Program)
	}{
		{"unbound label", func(p *Program) { p.JZ(CreateLabel("unbound")); p.Assemble(0) }},
		{"different program", func(p *Program) {
			l := CreateLabel("other")
			q := DefaultArch.CreateProgram()
			defer q.Free()
			q.Link(l)
			p.LEAQ(Ref(l), R8)
			p.Assemble(0)
		}},
		{"repeated label", func(p *Program) { l := CreateLabel("again"); p.Link(l); p.Link(l) }},
		{"wide immediate", func(p *Program) { p.MOVQ(int64(math.MaxInt32)+1, Ptr(RDX, 0)) }},
		{"invalid shift", func(p *Program) { p.SHLQ(256, R8) }},
		{"invalid index", func(p *Program) { p.LEAQ(Sib(R8, R9, 3, 0), RAX) }},
		{"wrong width", func(p *Program) { p.MOVQ(ECX, RDX) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := DefaultArch.CreateProgram()
			defer p.Free()
			defer func() {
				if recover() == nil {
					t.Fatal("accepted invalid IR operand")
				}
			}()
			tc.fn(p)
		})
	}
}

func TestCodecSignedImmediates(t *testing.T) {
	p := DefaultArch.CreateProgram()
	defer p.Free()
	// IMUL sign-extends its immediate. The element widths 128..255 must
	// not use the short form. The 32-bit mask below can use it.
	for _, n := range []int{127, 128, 255, 256} {
		p.IMULQ(n, RAX, RAX)
	}
	p.ORL(uint32(0xffffff80), EAX)
	p.XORL(255, EAX)
	want := "486bc07f" + "4869c080000000" + "4869c0ff000000" + "4869c000010000" + "83c880" + "35ff000000"
	if got := fmt.Sprintf("%x", p.Assemble(0)); got != want {
		t.Fatalf("emitted %s want %s", got, want)
	}
}
