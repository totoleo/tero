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

// Package x64 emits the small subset of amd64 instructions used by the
// Thrift codec. Operands are in source, destination order. Fixed instructions
// are written once. Only references to labels survive until layout.
package x64

import (
	"encoding/binary"
	"errors"
	"math"
)

type arch struct{}

var DefaultArch arch

func (arch) CreateProgram() *Program { return &Program{} }

// A link records an offset in the initial, long-branch layout. Position
// follows the label through successive passes that shorten local branches.
type Label struct {
	owner    *Program
	position int
}

func CreateLabel(_ string) *Label { return new(Label) }
func (l *Label) Evaluate() (int64, error) {
	if l == nil || l.owner == nil || !l.owner.done {
		return 0, errors.New("x64: unresolved codec label")
	}
	return int64(l.owner.base + uintptr(l.position)), nil
}

type Program struct {
	code []byte
	refs []reference
	base uintptr
	done bool
}

type reference struct {
	to, from *Label
	at       int
	low      uint32
	kind     byte
	short    bool
}

const (
	mark byte = iota
	relative
	delta
	packed
	// Short branch opcodes double as reference kinds.
	jump = 0xeb
)

// Reserve bounds initial capacity by the size of the IR. Code and fixups
// grow normally for larger programs. The hints affect allocation only.
func (p *Program) Reserve(n, codeBytes, refs int) {
	const maxHint = 1024
	if n > maxHint {
		n = maxHint
	}
	p.code = make([]byte, 0, n*codeBytes)
	p.refs = make([]reference, 0, n*refs)
}

func (p *Program) Free() {
	p.refs = nil
	p.code = nil
}
func (p *Program) Data(b []byte) { p.code = append(p.code, b...) }
func (p *Program) Link(l *Label) {
	if l == nil || l.owner != nil {
		panic("x64: invalid or repeated codec label")
	}
	l.owner = p
	l.position = len(p.code)
	p.refs = append(p.refs, reference{kind: mark, at: len(p.code), to: l})
}
func (p *Program) reference(kind byte, to, from *Label, low uint32) {
	r := reference{kind: kind, to: to, from: from, at: len(p.code), low: low}
	p.refs = append(p.refs, r)
	var hole [8]byte
	p.code = append(p.code, hole[:r.width()]...)
}
func (r reference) width() int {
	switch r.kind {
	case relative, delta:
		return 4
	case packed:
		return 8
	case jump:
		return 5
	default:
		return 6
	}
}

// Delta32 is a table entry relative to the start of its own table.
func (p *Program) Delta32(to, from *Label) { p.reference(delta, to, from, 0) }

// Packed stores the resume offset in the upper half of a VM result.
func (p *Program) Packed(to, from *Label, low uint32) { p.reference(packed, to, from, low) }
func (p *Program) JMP(to *Label)                      { p.reference(jump, to, nil, 0) }
func (p *Program) JB(to *Label)                       { p.reference(0x72, to, nil, 0) }
func (p *Program) JAE(to *Label)                      { p.reference(0x73, to, nil, 0) }
func (p *Program) JE(to *Label)                       { p.reference(0x74, to, nil, 0) }
func (p *Program) JZ(to *Label)                       { p.JE(to) }
func (p *Program) JNE(to *Label)                      { p.reference(0x75, to, nil, 0) }
func (p *Program) JNZ(to *Label)                      { p.JNE(to) }
func (p *Program) JBE(to *Label)                      { p.reference(0x76, to, nil, 0) }
func (p *Program) JA(to *Label)                       { p.reference(0x77, to, nil, 0) }
func (p *Program) JS(to *Label)                       { p.reference(0x78, to, nil, 0) }

// Keep the same forward-pass ordering as the original assembler. Before a
// forward target has been visited, its previous address is conservative.
// Branches only get shorter, so each changing pass removes at least 3 bytes.
func (p *Program) layout() {
	for i := range p.refs {
		r := &p.refs[i]
		if r.to == nil || r.to.owner != p || ((r.kind == packed || r.kind == delta) && (r.from == nil || r.from.owner != p)) {
			panic("x64: reference outside the codec program")
		}
	}
	for {
		removed := 0
		changed := false
		for i := range p.refs {
			r := &p.refs[i]
			if r.kind == mark {
				r.to.position = r.at - removed
				continue
			}
			if r.kind <= packed {
				continue
			}
			width := r.width()
			if !r.short {
				d := r.to.position - (r.at - removed + width)
				if d != int(int8(d)) {
					continue
				}
				r.short = true
				changed = true
			}
			removed += width - 2
		}
		if !changed {
			return
		}
	}
}

func putOffset(dst []byte, d int) {
	if d < math.MinInt32 || d > math.MaxInt32 {
		panic("x64: codec reference outside signed 32-bit range")
	}
	binary.LittleEndian.PutUint32(dst, uint32(d))
}

func (p *Program) Assemble(base uintptr) []byte {
	if p.done {
		panic("x64: codec program already assembled")
	}
	p.base = base
	p.layout()
	// The destination can only trail the source. Copy consecutive fixed bytes
	// together, consuming each placeholder at its original width.
	dst := p.code[:0]
	start := 0
	for _, r := range p.refs {
		if r.kind == mark {
			continue
		}
		dst = append(dst, p.code[start:r.at]...)
		start = r.at + r.width()
		at := len(dst)
		off := r.to.position
		if r.short {
			d := off - at - 2
			if d != int(int8(d)) {
				panic("x64: invalid short jump")
			}
			dst = append(dst, r.kind, byte(d))
			continue
		}
		dst = dst[:at+r.width()]
		site := dst[at:]
		switch r.kind {
		case relative:
			putOffset(site, off-len(dst))
		case delta:
			putOffset(site, off-r.from.position)
		case packed:
			binary.LittleEndian.PutUint32(site, r.low)
			putOffset(site[4:], off-r.from.position)
		case jump:
			site[0] = 0xe9
			putOffset(site[1:], off-len(dst))
		default:
			site[0], site[1] = 0x0f, r.kind+0x10
			putOffset(site[2:], off-len(dst))
		}
	}
	p.code = append(dst, p.code[start:]...)
	p.done = true
	return p.code
}
