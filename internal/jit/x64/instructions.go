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

import "encoding/binary"

func (p *Program) MOVB(a, z any) { p.move(b, a, z) }
func (p *Program) MOVW(a, z any) { p.move(w, a, z) }
func (p *Program) MOVL(a, z any) { p.move(d, a, z) }
func (p *Program) MOVQ(a, z any) {
	if r, ok := z.(register); ok && r.size() == x {
		if _, mem := a.(MemoryOperand); mem {
			p.rm(0x0f7e, 0xf3, false, r, a, q)
		} else {
			p.rm(0x0f6e, 0x66, true, r, a, q)
		}
		return
	}
	if r, ok := a.(register); ok && r.size() == x {
		p.rm(0x0f7e, 0x66, true, r, z, q)
		return
	}
	p.move(q, a, z)
}

func (p *Program) move(width register, a, z any) {
	var pre byte
	if width == w {
		pre = 0x66
	}
	var size uint32 = 1
	if width == b {
		size = 0
	}
	if r, ok := a.(register); ok {
		p.rm(0x88+size, pre, width == q, r.check(width), z, width)
		return
	}
	if m, ok := a.(MemoryOperand); ok {
		p.rm(0x8a+size, pre, width == q, z.(register).check(width), m, width)
		return
	}
	n := imm(a)
	if r, ok := z.(register); ok && (width != q || n != int64(int32(n))) {
		r.check(width)
		p.prefix(pre, width == q, 0, 0, r)
		p.code = append(p.code, byte(0xb0+8*size)|byte(r&7))
		if width == q {
			p.code = binary.LittleEndian.AppendUint64(p.code, uint64(n))
		} else {
			p.immediate(width, n)
		}
		return
	}
	p.rm(0xc6+size, pre, width == q, 0, z, width)
	p.immediate(width, n)
}

func (p *Program) LEAQ(a MemoryOperand, z Register64) { p.rm(0x8d, 0, true, z.check(q), a, q) }
func (p *Program) MOVZBL(a any, z Register32)         { p.rm(0x0fb6, 0, false, z.check(d), a, b) }
func (p *Program) MOVZBQ(a any, z Register64)         { p.rm(0x0fb6, 0, true, z.check(q), a, b) }
func (p *Program) MOVZWQ(a any, z Register64)         { p.rm(0x0fb7, 0, true, z.check(q), a, w) }
func (p *Program) MOVSLQ(a any, z Register64)         { p.rm(0x63, 0, true, z.check(q), a, d) }

func (p *Program) CMPB(a, z any) { p.binaryOp(b, 7, a, z) }
func (p *Program) CMPL(a, z any) { p.binaryOp(d, 7, a, z) }
func (p *Program) CMPQ(a, z any) { p.binaryOp(q, 7, a, z) }
func (p *Program) ADDL(a, z any) { p.binaryOp(d, 0, a, z) }
func (p *Program) ADDQ(a, z any) { p.binaryOp(q, 0, a, z) }
func (p *Program) ORL(a, z any)  { p.binaryOp(d, 1, a, z) }
func (p *Program) ORQ(a, z any)  { p.binaryOp(q, 1, a, z) }
func (p *Program) ANDL(a, z any) { p.binaryOp(d, 4, a, z) }
func (p *Program) ANDQ(a, z any) { p.binaryOp(q, 4, a, z) }
func (p *Program) SUBQ(a, z any) { p.binaryOp(q, 5, a, z) }
func (p *Program) XORL(a, z any) { p.binaryOp(d, 6, a, z) }

// Integer arithmetic uses the same three-bit operation identifier in
// register opcodes, accumulator opcodes and immediate ModR/M fields.
func (p *Program) binaryOp(width, op register, a, z any) {
	opcode := uint32(op) << 3
	if width != b {
		opcode++
	}
	if r, ok := a.(register); ok {
		p.rm(opcode, 0, width == q, r.check(width), z, width)
		return
	}
	if m, ok := a.(MemoryOperand); ok {
		p.rm(opcode+2, 0, width == q, z.(register).check(width), m, width)
		return
	}
	n := imm(a)
	// For a 32-bit destination, a sign-extended byte may also have
	// been supplied as the equivalent unsigned 32-bit mask.
	if width == d && n == int64(uint32(n)) {
		n = int64(int32(n))
	}
	if width != b && n == int64(int8(n)) {
		p.rm(0x83, 0, width == q, op, z, width)
		p.code = append(p.code, byte(n))
		return
	}
	if r, ok := z.(register); ok && r.check(width)&15 == 0 {
		p.prefix(0, width == q, 0, 0, 0)
		p.code = append(p.code, byte(opcode+4))
	} else {
		p.rm(0x80+(opcode&1), 0, width == q, op, z, width)
	}
	p.immediate(width, n)
}

func (p *Program) TESTL(a, z any) { p.test(d, a, z) }
func (p *Program) TESTQ(a, z any) { p.test(q, a, z) }
func (p *Program) test(width register, a, z any) {
	if r, ok := a.(register); ok {
		p.rm(0x85, 0, width == q, r.check(width), z, width)
		return
	}
	if r, ok := z.(register); ok && r.check(width)&15 == 0 {
		p.prefix(0, width == q, 0, 0, 0)
		p.code = append(p.code, 0xa9)
	} else {
		p.rm(0xf7, 0, width == q, 0, z, width)
	}
	p.immediate(width, imm(a))
}

func (p *Program) IMULQ(a any, s, z Register64) {
	n := imm(a)
	if n == int64(int8(n)) {
		p.rm(0x6b, 0, true, z.check(q), s, q)
		p.code = append(p.code, byte(n))
	} else {
		p.rm(0x69, 0, true, z.check(q), s, q)
		p.immediate(q, n)
	}
}
func (p *Program) BSWAPL(r Register32) { p.swap(r.check(d)) }
func (p *Program) BSWAPQ(r Register64) { p.swap(r.check(q)) }
func (p *Program) swap(r register) {
	p.prefix(0, r.size() == q, 0, 0, r)
	p.code = append(p.code, 0x0f, 0xc8|byte(r&7))
}
func (p *Program) ROLW(a any, r Register16) { p.shift(w, 0, a, r) }
func (p *Program) SHLL(a any, r Register32) { p.shift(d, 4, a, r) }
func (p *Program) SHLQ(a any, r Register64) { p.shift(q, 4, a, r) }
func (p *Program) SHRQ(a any, r Register64) { p.shift(q, 5, a, r) }
func (p *Program) shift(width, op register, a any, r register) {
	var pre byte
	if width == w {
		pre = 0x66
	}
	if a == CL {
		p.rm(0xd3, pre, width == q, op, r, width)
		return
	}
	n := imm(a)
	if n == 1 {
		p.rm(0xd1, pre, width == q, op, r, width)
		return
	}
	p.rm(0xc1, pre, width == q, op, r, width)
	p.immediate(b, n)
}

func (p *Program) MOVDQU(a, z any) {
	if r, ok := a.(register); ok {
		p.rm(0x0f7f, 0xf3, false, r.check(x), z, x)
	} else {
		p.rm(0x0f6f, 0xf3, false, z.(register).check(x), a, x)
	}
}
func (p *Program) PADDUSB(a, z XMMRegister)             { p.rm(0x0fdc, 0x66, false, z.check(x), a, x) }
func (p *Program) PMOVMSKB(a XMMRegister, z Register32) { p.rm(0x0fd7, 0x66, false, z.check(d), a, x) }
func (p *Program) PSHUFB(a, z XMMRegister)              { p.rm(0x0f3800, 0x66, false, z.check(x), a, x) }
func (p *Program) JMPQ(r Register64)                    { p.rm(0xff, 0, false, 4, r, q) }
func (p *Program) RET()                                 { p.code = append(p.code, 0xc3) }
