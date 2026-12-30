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
	"encoding/binary"
	"math"
)

// The low nibble is the hardware register number. The high nibble tags
// the register file and operand width, including the byte REX convention.
type register byte
type Register8 = register
type Register16 = register
type Register32 = register
type Register64 = register
type XMMRegister = register

const (
	b register = 0x10
	w register = 0x20
	d register = 0x30
	q register = 0x40
	x register = 0x50
)
const (
	AL   = b
	CL   = b + 1
	R10b = b + 10
	R11b = b + 11
	AX   = w
	DX   = w + 2
	R11w = w + 11
	EAX  = d
	ECX  = d + 1
	EDX  = d + 2
	EBX  = d + 3
	ESI  = d + 6
	R10d = d + 10
	R11d = d + 11
	RAX  = q
	RCX  = q + 1
	RDX  = q + 2
	RBX  = q + 3
	RSI  = q + 6
	RDI  = q + 7
	R8   = q + 8
	R9   = q + 9
	R10  = q + 10
	R11  = q + 11
	R12  = q + 12
	R13  = q + 13
	R15  = q + 15
	XMM0 = x
	XMM1 = x + 1
	XMM2 = x + 2
	XMM3 = x + 3
	XMM4 = x + 4
	XMM5 = x + 5
	XMM6 = x + 6
	XMM7 = x + 7
)

func (r register) size() register { return r & 0xf0 }
func (r register) check(width register) register {
	if r.size() != width {
		panic("x64: codec register has the wrong width")
	}
	return r
}

// Memory operands are values. They never outlive the current instruction.
type MemoryOperand struct {
	ref       *Label
	disp      int32
	base, idx register
	shift     uint8
}

func Ptr(base Register64, off int32) MemoryOperand {
	return MemoryOperand{base: base.check(q), disp: off}
}
func Sib(base, idx Register64, scale uint8, off int32) MemoryOperand {
	a := MemoryOperand{base: base.check(q), idx: idx.check(q), disp: off}
	if idx == q+4 {
		panic("x64: stack pointer used as an index")
	}
	switch scale {
	case 1:
	case 2:
		a.shift = 1
	case 4:
		a.shift = 2
	case 8:
		a.shift = 3
	default:
		panic("x64: invalid address scale")
	}
	return a
}
func Ref(l *Label) MemoryOperand {
	if l == nil {
		panic("x64: missing RIP reference")
	}
	return MemoryOperand{ref: l}
}

func imm(a any) int64 {
	switch n := a.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case uint64:
		return int64(n)
	case uintptr:
		return int64(n)
	case int32:
		return int64(n)
	case uint32:
		return int64(n)
	case uint16:
		return int64(n)
	case uint8:
		return int64(n)
	case int8:
		return int64(n)
	case int16:
		return int64(n)
	case uint:
		return int64(n)
	default:
		panic("x64: unsupported codec immediate")
	}
}
func (p *Program) immediate(width register, n int64) {
	switch width {
	case b:
		if n < math.MinInt8 || n > math.MaxUint8 {
			panic("x64: 8-bit immediate overflow")
		}
		p.code = append(p.code, byte(n))
	case w:
		if n < math.MinInt16 || n > math.MaxUint16 {
			panic("x64: 16-bit immediate overflow")
		}
		p.code = binary.LittleEndian.AppendUint16(p.code, uint16(n))
	case d:
		if n < math.MinInt32 || n > math.MaxUint32 {
			panic("x64: 32-bit immediate overflow")
		}
		p.code = binary.LittleEndian.AppendUint32(p.code, uint32(n))
	case q:
		if n != int64(int32(n)) {
			panic("x64: sign-extended immediate overflow")
		}
		p.code = binary.LittleEndian.AppendUint32(p.code, uint32(n))
	default:
		panic("x64: invalid immediate width")
	}
}

func (p *Program) prefix(pre byte, wide bool, field, index, base register) {
	if pre != 0 {
		p.code = append(p.code, pre)
	}
	rex := byte(0x40) | byte(field&8)>>1 | byte(index&8)>>2 | byte(base&8)>>3
	if wide {
		rex |= 8
	}
	if rex != 0x40 || (base.size() == b && base&7 >= 4) || (field.size() == b && field&7 >= 4) {
		p.code = append(p.code, rex)
	}
}

func (p *Program) opcode(op uint32) {
	if op > 0xffff {
		p.code = append(p.code, byte(op>>16))
	}
	if op > 0xff {
		p.code = append(p.code, byte(op>>8))
	}
	p.code = append(p.code, byte(op))
}

// rm emits the ModR/M field and its optional indexed address. The required
// width applies to register operands. Memory width follows the opcode.
func (p *Program) rm(op uint32, pre byte, wide bool, field register, src any, width register) {
	bits := byte(field&7) << 3
	if r, ok := src.(register); ok {
		r.check(width)
		p.prefix(pre, wide, field, 0, r)
		p.opcode(op)
		p.code = append(p.code, 0xc0|bits|byte(r&7))
		return
	}
	a := src.(MemoryOperand)
	if a.ref != nil {
		if op != 0x8d {
			panic("x64: codec uses RIP references only for LEA")
		}
		p.prefix(pre, wide, field, 0, 0)
		p.opcode(op)
		p.code = append(p.code, bits|5)
		p.reference(relative, a.ref, nil, 0)
		return
	}
	a.base.check(q)
	p.prefix(pre, wide, field, a.idx, a.base)
	p.opcode(op)
	base := byte(a.base & 7)
	if a.disp != 0 || base == 5 {
		if a.disp == int32(int8(a.disp)) {
			bits |= 0x40
		} else {
			bits |= 0x80
		}
	}
	if a.idx != 0 || base == 4 {
		index := byte(4)
		if a.idx != 0 {
			index = byte(a.idx & 7)
		}
		p.code = append(p.code, bits|4, a.shift<<6|index<<3|base)
	} else {
		p.code = append(p.code, bits|base)
	}
	switch bits & 0xc0 {
	case 0x40:
		p.code = append(p.code, byte(a.disp))
	case 0x80:
		p.code = binary.LittleEndian.AppendUint32(p.code, uint32(a.disp))
	}
}
