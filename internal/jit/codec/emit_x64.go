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

package codec

import (
	"math"
	"sync"
	"unsafe"

	"github.com/cloudwego/frugal/internal/defs"
	"github.com/cloudwego/frugal/internal/jit/vm"
	x86_64 "github.com/cloudwego/frugal/internal/jit/x64"
)

func xPtr(r x86_64.Register64, off int32) x86_64.MemoryOperand {
	return x86_64.Ptr(r, off)
}

func xSib(base, idx x86_64.Register64, scale uint8, disp int32) x86_64.MemoryOperand {
	return x86_64.Sib(base, idx, scale, disp)
}

var (
	x64HasSSSE3    = vm.HasSSSE3()
	x64HasFSRM     = vm.HasFSRM()
	x64BswapMask64 = [16]byte{7, 6, 5, 4, 3, 2, 1, 0, 15, 14, 13, 12, 11, 10, 9, 8}
	x64BswapMask32 = [16]byte{3, 2, 1, 0, 7, 6, 5, 4, 11, 10, 9, 8, 15, 14, 13, 12}
	x64BswapMask16 = [16]byte{1, 0, 3, 2, 5, 4, 7, 6, 9, 8, 11, 10, 13, 12, 15, 14}
)

// emitSIMDBswapX64 byte-swaps RCX elements of elemSize (2, 4, or 8 bytes)
// from RSI to RDI using SSSE3 PSHUFB (32B/iter + 16B tail) when available + scalar tail.
// Clobbers RAX, RDX, RSI, RDI, RCX, XMM0, XMM1, XMM2.
func emitSIMDBswapX64(p *x86_64.Program, newLabel func(string) *x86_64.Label, elemSize int64) {
	lTail := newLabel("bs_tail")
	lDone := newLabel("bs_done")

	if x64HasSSSE3 {
		elemsPer32 := int64(32 / elemSize)
		elemsPer16 := int64(16 / elemSize)
		var maskPtr uintptr
		switch elemSize {
		case 8:
			maskPtr = uintptr(unsafe.Pointer(&x64BswapMask64[0]))
		case 4:
			maskPtr = uintptr(unsafe.Pointer(&x64BswapMask32[0]))
		case 2:
			maskPtr = uintptr(unsafe.Pointer(&x64BswapMask16[0]))
		}
		lVec := newLabel("bs_vec")
		lTail16 := newLabel("bs_tail16")
		p.CMPQ(elemsPer16, x86_64.RCX)
		p.JB(lTail)
		p.MOVQ(maskPtr, x86_64.RAX)
		p.MOVDQU(xPtr(x86_64.RAX, 0), x86_64.XMM2)
		p.CMPQ(elemsPer32, x86_64.RCX)
		p.JB(lTail16)
		p.Link(lVec)
		p.MOVDQU(xPtr(x86_64.RSI, 0), x86_64.XMM0)
		p.MOVDQU(xPtr(x86_64.RSI, 16), x86_64.XMM1)
		p.PSHUFB(x86_64.XMM2, x86_64.XMM0)
		p.PSHUFB(x86_64.XMM2, x86_64.XMM1)
		p.MOVDQU(x86_64.XMM0, xPtr(x86_64.RDI, 0))
		p.MOVDQU(x86_64.XMM1, xPtr(x86_64.RDI, 16))
		p.ADDQ(int64(32), x86_64.RSI)
		p.ADDQ(int64(32), x86_64.RDI)
		p.SUBQ(elemsPer32, x86_64.RCX)
		p.CMPQ(elemsPer32, x86_64.RCX)
		p.JAE(lVec)

		p.Link(lTail16)
		p.CMPQ(elemsPer16, x86_64.RCX)
		p.JB(lTail)
		p.MOVDQU(xPtr(x86_64.RSI, 0), x86_64.XMM0)
		p.PSHUFB(x86_64.XMM2, x86_64.XMM0)
		p.MOVDQU(x86_64.XMM0, xPtr(x86_64.RDI, 0))
		p.ADDQ(int64(16), x86_64.RSI)
		p.ADDQ(int64(16), x86_64.RDI)
		p.SUBQ(elemsPer16, x86_64.RCX)
	}

	p.Link(lTail)
	p.TESTQ(x86_64.RCX, x86_64.RCX)
	p.JZ(lDone)
	lScal := newLabel("bs_scal")
	p.Link(lScal)
	switch elemSize {
	case 8:
		p.MOVQ(xPtr(x86_64.RSI, 0), x86_64.RAX)
		p.BSWAPQ(x86_64.RAX)
		p.MOVQ(x86_64.RAX, xPtr(x86_64.RDI, 0))
		p.ADDQ(int64(8), x86_64.RSI)
		p.ADDQ(int64(8), x86_64.RDI)
	case 4:
		p.MOVL(xPtr(x86_64.RSI, 0), x86_64.EAX)
		p.BSWAPL(x86_64.EAX)
		p.MOVL(x86_64.EAX, xPtr(x86_64.RDI, 0))
		p.ADDQ(int64(4), x86_64.RSI)
		p.ADDQ(int64(4), x86_64.RDI)
	case 2:
		p.MOVW(xPtr(x86_64.RSI, 0), x86_64.AX)
		p.ROLW(8, x86_64.AX)
		p.MOVW(x86_64.AX, xPtr(x86_64.RDI, 0))
		p.ADDQ(int64(2), x86_64.RSI)
		p.ADDQ(int64(2), x86_64.RDI)
	}
	p.SUBQ(int64(1), x86_64.RCX)
	p.JNZ(lScal)
	p.Link(lDone)
}

func fitsInt32(v int64) bool {
	return v >= math.MinInt32 && v <= math.MaxInt32
}

// --- AMD64 Leaf-Frame Encoder Codegen ---
// Reserved (NEVER touched): RSP, RBP (FP), R14 (g), XMM15.
// Dedicated: R15=CTX, R12=BUF, R13=BLEN, RBX=POS, R8=WP, R9=ST.

// Optional, installed at package initialization only for supported toolchains.
// The generated code falls through to the regular Go exit on every miss.
var emitStringMapX64 func(g *encGenX64, measure bool) *x86_64.Label
var emitSlotMapX64 func(g *encGenX64, md *mapDesc, measure bool) *x86_64.Label

type encGenX64 struct {
	frames  []uint8
	slot    uint8
	p       *x86_64.Program
	ir      *encIR
	lStart  *x86_64.Label
	lbl     []*x86_64.Label
	lNoMem  *x86_64.Label
	lDone   *x86_64.Label
	lErrOut *x86_64.Label

	wpOff  int64
	bufOff int64
}

func (g *encGenX64) flushWP() {
	if g.wpOff != 0 {
		if fitsInt32(g.wpOff) {
			g.p.ADDQ(g.wpOff, x86_64.R8)
		} else {
			g.p.MOVQ(g.wpOff, x86_64.RAX)
			g.p.ADDQ(x86_64.RAX, x86_64.R8)
		}
		g.wpOff = 0
	}
}

func (g *encGenX64) flushBuf() {
	if g.bufOff != 0 {
		if fitsInt32(g.bufOff) {
			g.p.ADDQ(g.bufOff, x86_64.RBX)
		} else {
			g.p.MOVQ(g.bufOff, x86_64.RAX)
			g.p.ADDQ(x86_64.RAX, x86_64.RBX)
		}
		g.bufOff = 0
	}
}

func (g *encGenX64) flushAll() {
	g.flushWP()
	g.flushBuf()
}

func (g *encGenX64) newLabel(prefix string) *x86_64.Label {
	return x86_64.CreateLabel(prefix)
}

// leafBodyX64 accepts unconditional scalars and at most one payload.
// Check the fixed byte count before sharing the body with other loops.
func leafBodyX64(ir *encIR) []encInstr {
	if !ir.flatMeasure || len(ir.flatTerms) > 1 {
		return nil
	}
	body := ir.ins[ir.ins[0].to:]
	// Allow 32 scalar fields and up to ten checks, seeks and other instructions.
	if len(body) < 3 || len(body) > 32+10 || body[len(body)-1].op != eHalt {
		return nil
	}
	stop := body[len(body)-2]
	if stop.op != eWriteByte || stop.iv != 0 {
		return nil
	}
	fields := body[:len(body)-2]
	var wp int64
	fixed := 1 // STOP
	payload := false
	for _, in := range fields {
		switch in.op {
		case eWriteFieldScalarAt:
			if !fitsInt32(wp + in.iv) {
				return nil
			}
			width := int(in.aux)
			if width == 5 { // enum
				width = 4
			}
			fixed += 3 + width
		case eWriteHdr:
			fixed += 3
		case eNop, eSizeCheck:
		case eSeek:
			wp += in.iv
			if wp < 0 || !fitsInt32(wp) {
				return nil
			}
		case eWriteStr:
			if payload || len(ir.flatTerms) != 1 || ir.flatTerms[0].mult != 1 ||
				ir.flatTerms[0].lenOff != uintptr(wp+8) {
				return nil
			}
			payload = true
			fixed += 4
		default:
			return nil
		}
	}
	if payload != (len(ir.flatTerms) == 1) || fixed != ir.flatBase {
		return nil
	}
	return body[:len(body)-1]
}

// Go checks the complete output size before entry. RBX holds the dynamic
// displacement and bufOff tracks the fixed bytes.
func emitLeafEncoderAMD64(ir *encIR) []byte {
	body := leafBodyX64(ir)
	if len(body) == 0 {
		return nil
	}
	fields, stop := body[:len(body)-1], body[len(body)-1]
	p := x86_64.DefaultArch.CreateProgram()
	defer p.Free()
	g := encGenX64{p: p}
	p.MOVQ(xPtr(x86_64.RDI, 0), x86_64.R12)
	p.MOVQ(xPtr(x86_64.RDI, 8), x86_64.R8)
	p.XORL(x86_64.EBX, x86_64.EBX)
	for _, in := range fields {
		switch in.op {
		case eWriteFieldScalarAt, eSeek, eWriteHdr:
			g.emitInstr(in)
		case eWriteStr:
			// Use the length checked by Go. The copy handles empty strings.
			p.MOVQ(xPtr(x86_64.R8, int32(g.wpOff)), x86_64.RSI)
			p.MOVQ(xPtr(x86_64.RDI, 16), x86_64.RCX)
			p.MOVL(x86_64.ECX, x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
			p.MOVL(x86_64.EAX, xPtr(x86_64.R12, int32(g.bufOff)))
			g.bufOff += 4
			p.LEAQ(xPtr(x86_64.R12, int32(g.bufOff)), x86_64.RDI)
			p.MOVQ(x86_64.RCX, x86_64.RBX)
			emitFastCopyX64(p)
		}
	}
	g.emitInstr(stop)
	if g.bufOff != int64(ir.flatBase) {
		return nil
	}
	p.XORL(x86_64.EAX, x86_64.EAX)
	p.RET()
	return p.Assemble(0)
}

func emitEncoderAMD64(ir *encIR) ([]byte, error) {
	p := x86_64.DefaultArch.CreateProgram()
	p.Reserve(len(ir.ins), 48, 2)
	defer p.Free()

	g := &encGenX64{
		frames:  ir.frameSlots(),
		p:       p,
		ir:      ir,
		lStart:  x86_64.CreateLabel("_start"),
		lbl:     make([]*x86_64.Label, len(ir.ins)+1),
		lNoMem:  x86_64.CreateLabel("_nomem"),
		lDone:   x86_64.CreateLabel("_done"),
		lErrOut: x86_64.CreateLabel("_errout"),
	}
	for _, in := range ir.ins {
		if in.isBranch() && in.to >= 0 && in.to <= len(ir.ins) && g.lbl[in.to] == nil {
			g.lbl[in.to] = x86_64.CreateLabel("_ir")
		}
	}

	p.Link(g.lStart)
	g.emitLoadCtx()

	for pc := 0; pc < len(ir.ins); pc++ {
		if g.lbl[pc] != nil {
			g.flushAll()
			p.Link(g.lbl[pc])
		}
		in := ir.ins[pc]
		// Peephole: fuse eWriteHdr(tag, id) + eWriteScalar(1) into a single 32-bit MOVL store.
		if in.op == eWriteHdr && pc+1 < len(ir.ins) && g.lbl[pc+1] == nil &&
			ir.ins[pc+1].op == eWriteScalar && ir.ins[pc+1].iv == 1 {
			if !fitsInt32(g.wpOff) {
				g.flushWP()
			}
			if !fitsInt32(g.bufOff + 4) {
				g.flushBuf()
			}
			idBE := ((in.iv & 0xff) << 8) | ((in.iv >> 8) & 0xff)
			hdr24 := (int64(in.uv) & 0xff) | (idBE << 8)
			p.MOVZBL(xPtr(x86_64.R8, int32(g.wpOff)), x86_64.EAX)
			p.SHLL(24, x86_64.EAX)
			p.ORL(hdr24, x86_64.EAX)
			p.MOVL(x86_64.EAX, xSib(x86_64.R12, x86_64.RBX, 1, int32(g.bufOff)))
			g.bufOff += 4
			pc++
			continue
		}
		if g.frames != nil {
			g.slot = g.frames[pc]
		}
		g.emitInstr(in)
	}
	g.flushAll()
	if g.lbl[len(ir.ins)] != nil {
		p.Link(g.lbl[len(ir.ins)])
	}

	p.Link(g.lDone)
	g.emitSaveCtx()
	p.XORL(x86_64.EAX, x86_64.EAX) // ExitDone = 0
	p.RET()

	p.Link(g.lNoMem)
	p.MOVQ(int64(vm.ErrNoMem), xPtr(x86_64.R15, vm.EncOffErrCode))
	p.Link(g.lErrOut)
	g.emitSaveCtx()
	p.MOVL(int64(vm.ExitError), x86_64.EAX)
	p.RET()

	return p.Assemble(0), nil
}

var encLoadX64 fixedX64

func (g *encGenX64) emitLoadCtx() {
	encLoadX64.emit(g.p, func(p *x86_64.Program) {
		p.MOVQ(x86_64.RDI, x86_64.R15)
		p.MOVQ(xPtr(x86_64.R15, vm.EncOffBufPtr), x86_64.R12)
		p.MOVQ(xPtr(x86_64.R15, vm.EncOffBufLen), x86_64.R13)
		p.MOVQ(xPtr(x86_64.R15, vm.EncOffPos), x86_64.RBX)
		p.MOVQ(xPtr(x86_64.R15, vm.EncOffWP), x86_64.R8)
	})
	if g.frames == nil {
		g.p.MOVQ(xPtr(x86_64.R15, vm.EncOffST), x86_64.R9)
	}
}

var encSaveX64 fixedX64

func (g *encGenX64) emitSaveCtx() {
	encSaveX64.emit(g.p, func(p *x86_64.Program) {
		p.MOVQ(x86_64.RBX, xPtr(x86_64.R15, vm.EncOffPos))
		p.MOVQ(x86_64.R8, xPtr(x86_64.R15, vm.EncOffWP))
	})
	if g.frames == nil {
		g.p.MOVQ(x86_64.R9, xPtr(x86_64.R15, vm.EncOffST))
	}
}

func (g *encGenX64) emitVMExit(exitCode int64, resumeLbl *x86_64.Label) {
	p := g.p
	p.LEAQ(x86_64.Ref(resumeLbl), x86_64.RAX)
	p.LEAQ(x86_64.Ref(g.lStart), x86_64.RDX)
	p.SUBQ(x86_64.RDX, x86_64.RAX)
	p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.EncOffResumeOff))
	g.emitSaveCtx()
	p.MOVL(exitCode, x86_64.EAX)
	p.RET()
}

// x64MaskedBytes is enabled only when the host and OS support the
// full AVX-512 byte mask and vector state. Other targets retain the old path.
var x64MaskedBytes bool

// emitMaskedBytes handles 0..32 bytes from RSI to RDI (length in RCX).
// Only the low length bytes are loaded and stored. This also covers a nil
// source on zero length. YMM16 avoids touching the legacy SSE register bank.
// RAX, K1 and YMM16 are scratch. Caller has checked destination capacity.
func (g *encGenX64) emitMaskedBytes(rep, disjoint bool) {
	p := g.p
	large, done := g.newLabel("mbLarge"), g.newLabel("mbDone")
	// Retain the caller's original copy mode for overlapping writes.
	// Valid ranges cannot wrap, so an unsigned subtraction also accepts
	// a destination below the source. Both modes copy forward there.
	if !disjoint {
		p.MOVQ(x86_64.RDI, x86_64.RAX)
		p.SUBQ(x86_64.RSI, x86_64.RAX)
		p.CMPQ(x86_64.RCX, x86_64.RAX)
		p.JB(large)
	}
	p.CMPQ(int64(32), x86_64.RCX)
	p.JA(large)
	p.MOVL(int64(-1), x86_64.EAX)
	p.Data([]byte{
		0xc4, 0xe2, 0x70, 0xf5, 0xc0, // BZHI ECX, EAX, EAX
		0xc5, 0xfb, 0x92, 0xc8, // KMOVD EAX, K1
		0x62, 0xe1, 0x7f, 0xa9, 0x6f, 0x06, // VMOVDQU8 (RSI), YMM16{K1}{Z}
		0x62, 0xe1, 0x7f, 0x29, 0x7f, 0x07, // VMOVDQU8 YMM16, (RDI){K1}
	})
	p.JMP(done)
	p.Link(large)
	if rep {
		p.Data([]byte{0xf3, 0xa4}) // REP MOVSB
	} else {
		emitFastCopyX64(p)
	}
	p.Link(done)
}

// A fixed block contains only instructions and local relative branches.
// Its builder must never depend on an IR, a per-program label or the CPU
// of the caller. Data embeds a copy in the program, with no extra jump.
type fixedX64 struct {
	once sync.Once
	code []byte
}

func (b *fixedX64) emit(p *x86_64.Program, build func(*x86_64.Program)) {
	b.once.Do(func() {
		q := x86_64.DefaultArch.CreateProgram()
		defer q.Free()
		build(q)
		b.code = q.Assemble(0)
	})
	// Once also completes on panic. If an outer caller recovered, compile
	// in place on later attempts instead of embedding an empty block.
	if len(b.code) == 0 {
		build(p)
		return
	}
	p.Data(b.code)
}

var copyBlockX64 fixedX64

func emitFastCopyX64(p *x86_64.Program) {
	copyBlockX64.emit(p, func(q *x86_64.Program) {
		g := encGenX64{p: q}
		assembleFastCopyX64(q, g.newLabel)
	})
}

// assembleFastCopyX64 copies length bytes from src (RSI) to dst (RDI), where
// dst=RDI, src=RSI, length=RCX. Uses SSE2 MOVDQU (16B/32B) with overlapping
// tails for small/medium copies and ERMS REP MOVSB for >=256B.
// Clobbers RAX, RDX, RDI, RSI, RCX, XMM0, XMM1, XMM2, XMM3.
func assembleFastCopyX64(p *x86_64.Program, newLabel func(string) *x86_64.Label) {
	lLt16 := newLabel("cp_lt16")
	lLt8 := newLabel("cp_lt8")
	lLt4 := newLabel("cp_lt4")
	l1 := newLabel("cp_1")
	lGt32 := newLabel("cp_gt32")
	lLoop32 := newLabel("cp_loop32")
	lRep := newLabel("cp_rep")
	lDone := newLabel("cp_done")

	p.CMPQ(int64(16), x86_64.RCX)
	p.JB(lLt16)
	p.CMPQ(int64(32), x86_64.RCX)
	p.JA(lGt32)
	// 16..32 bytes: 2 overlapping SSE2 16-byte moves (zero loops).
	p.MOVDQU(xPtr(x86_64.RSI, 0), x86_64.XMM0)
	p.MOVDQU(xSib(x86_64.RSI, x86_64.RCX, 1, -16), x86_64.XMM1)
	p.MOVDQU(x86_64.XMM0, xPtr(x86_64.RDI, 0))
	p.MOVDQU(x86_64.XMM1, xSib(x86_64.RDI, x86_64.RCX, 1, -16))
	p.JMP(lDone)

	p.Link(lGt32)
	p.CMPQ(int64(256), x86_64.RCX)
	p.JAE(lRep)
	// Snapshot the tail before writing any chunks. On a leftward move,
	// earlier stores can overwrite bytes that the overlapping tail reads.
	p.MOVDQU(xSib(x86_64.RSI, x86_64.RCX, 1, -32), x86_64.XMM2)
	p.MOVDQU(xSib(x86_64.RSI, x86_64.RCX, 1, -16), x86_64.XMM3)
	p.Link(lLoop32)
	p.MOVDQU(xPtr(x86_64.RSI, 0), x86_64.XMM0)
	p.MOVDQU(xPtr(x86_64.RSI, 16), x86_64.XMM1)
	p.MOVDQU(x86_64.XMM0, xPtr(x86_64.RDI, 0))
	p.MOVDQU(x86_64.XMM1, xPtr(x86_64.RDI, 16))
	p.ADDQ(int64(32), x86_64.RSI)
	p.ADDQ(int64(32), x86_64.RDI)
	p.SUBQ(int64(32), x86_64.RCX)
	p.CMPQ(int64(32), x86_64.RCX)
	p.JA(lLoop32)
	// The advanced RDI plus the remaining RCX still points to the end.
	p.MOVDQU(x86_64.XMM2, xSib(x86_64.RDI, x86_64.RCX, 1, -32))
	p.MOVDQU(x86_64.XMM3, xSib(x86_64.RDI, x86_64.RCX, 1, -16))
	p.JMP(lDone)

	// >=256 bytes: hardware ERMS REP MOVSB (DF=0 guaranteed by Go ABI).
	p.Link(lRep)
	p.Data([]byte{0xf3, 0xa4})
	p.JMP(lDone)

	// 0..15 bytes: overlapping power-of-2 moves (zero loops).
	p.Link(lLt16)
	p.CMPQ(int64(8), x86_64.RCX)
	p.JB(lLt8)
	p.MOVQ(xPtr(x86_64.RSI, 0), x86_64.RAX)
	p.MOVQ(xSib(x86_64.RSI, x86_64.RCX, 1, -8), x86_64.RDX)
	p.MOVQ(x86_64.RAX, xPtr(x86_64.RDI, 0))
	p.MOVQ(x86_64.RDX, xSib(x86_64.RDI, x86_64.RCX, 1, -8))
	p.JMP(lDone)

	p.Link(lLt8)
	p.CMPQ(int64(4), x86_64.RCX)
	p.JB(lLt4)
	p.MOVL(xPtr(x86_64.RSI, 0), x86_64.EAX)
	p.MOVL(xSib(x86_64.RSI, x86_64.RCX, 1, -4), x86_64.EDX)
	p.MOVL(x86_64.EAX, xPtr(x86_64.RDI, 0))
	p.MOVL(x86_64.EDX, xSib(x86_64.RDI, x86_64.RCX, 1, -4))
	p.JMP(lDone)

	p.Link(lLt4)
	p.TESTQ(x86_64.RCX, x86_64.RCX)
	p.JZ(lDone)
	p.CMPQ(int64(2), x86_64.RCX)
	p.JB(l1)
	p.MOVW(xPtr(x86_64.RSI, 0), x86_64.AX)
	p.MOVW(xSib(x86_64.RSI, x86_64.RCX, 1, -2), x86_64.DX)
	p.MOVW(x86_64.AX, xPtr(x86_64.RDI, 0))
	p.MOVW(x86_64.DX, xSib(x86_64.RDI, x86_64.RCX, 1, -2))
	p.JMP(lDone)

	p.Link(l1)
	p.MOVB(xPtr(x86_64.RSI, 0), x86_64.AL)
	p.MOVB(x86_64.AL, xPtr(x86_64.RDI, 0))
	p.Link(lDone)
}

func (g *encGenX64) emitInlineCopy(dst, src, length x86_64.Register64) {
	if dst != x86_64.RDI {
		g.p.MOVQ(dst, x86_64.RDI)
	}
	if src != x86_64.RSI {
		g.p.MOVQ(src, x86_64.RSI)
	}
	if length != x86_64.RCX {
		g.p.MOVQ(length, x86_64.RCX)
	}
	if x64MaskedBytes {
		g.emitMaskedBytes(false, false)
		return
	}
	emitFastCopyX64(g.p)
}

func (g *encGenX64) emitLoadEncStackBase(dst x86_64.Register64) {
	p := g.p
	lHave := g.newLabel("ehstk")
	p.MOVQ(xPtr(x86_64.R15, vm.EncOffStackPtr), dst)
	p.TESTQ(dst, dst)
	p.JNZ(lHave)
	p.LEAQ(xPtr(x86_64.R15, vm.EncOffInlineStack), dst)
	p.Link(lHave)
}

// Emit a direct loop for a complete string or binary sequence when
// it fits in the remaining loop budget. R10 and R11 retain the cursor
// and count across copies. The regular loop still handles VM exits
// for scheduling and NocopyWriter callbacks.
func (g *encGenX64) emitPayloadLoop(in encInstr) {
	p := g.p
	slow := g.newLabel("plslow")
	done := g.lbl[in.to]
	stride := int64(16)
	if defs.Tag(in.uv) == defs.T_binary {
		stride = 24
	}
	p.MOVQ(xPtr(x86_64.R8, 8), x86_64.R11)
	p.TESTQ(x86_64.R11, x86_64.R11)
	p.JZ(done)
	p.CMPQ(xPtr(x86_64.R15, vm.EncOffLoopBudget), x86_64.R11)
	p.JAE(slow)
	if in.op == eListIfEmpty {
		p.CMPQ(int64(0), xPtr(x86_64.R15, vm.EncOffHasNoCopy))
		p.JNE(slow)
	}
	p.MOVQ(xPtr(x86_64.R8, 0), x86_64.R10)
	p.SUBQ(x86_64.R11, xPtr(x86_64.R15, vm.EncOffLoopBudget))
	if in.op == eIfNil {
		// Measurement only needs each length and its four-byte prefix.
		loop := g.newLabel("plsize")
		p.LEAQ(xSib(x86_64.RBX, x86_64.R11, 4, 0), x86_64.RBX)
		if stride == 16 {
			// Two independent sums over four string headers. The original
			// scalar loop handles the remaining one to three elements.
			block := g.newLabel("plsize4")
			p.CMPQ(int64(4), x86_64.R11)
			p.JB(loop)
			p.XORL(x86_64.EAX, x86_64.EAX)
			p.Link(block)
			p.ADDQ(xPtr(x86_64.R10, 8), x86_64.RBX)
			p.ADDQ(xPtr(x86_64.R10, 24), x86_64.RAX)
			p.ADDQ(xPtr(x86_64.R10, 40), x86_64.RBX)
			p.ADDQ(xPtr(x86_64.R10, 56), x86_64.RAX)
			p.ADDQ(int64(64), x86_64.R10)
			p.SUBQ(int64(4), x86_64.R11)
			p.CMPQ(int64(4), x86_64.R11)
			p.JAE(block)
			p.ADDQ(x86_64.RAX, x86_64.RBX)
			p.TESTQ(x86_64.R11, x86_64.R11)
			p.JZ(done)
		}
		p.Link(loop)
		p.ADDQ(xPtr(x86_64.R10, 8), x86_64.RBX)
		p.ADDQ(stride, x86_64.R10)
		p.SUBQ(int64(1), x86_64.R11)
		p.JNZ(loop)
		p.JMP(done)
	} else {
		if x64HasFSRM {
			// Different initial lengths favor a copy without size
			// branches. Neither path assumes anything about later items.
			regular := g.newLabel("plregular")
			p.CMPQ(int64(2), x86_64.R11)
			p.JB(regular)
			p.MOVQ(xPtr(x86_64.R10, 8), x86_64.RAX)
			p.CMPQ(xPtr(x86_64.R10, int32(stride+8)), x86_64.RAX)
			p.JE(regular)
			g.emitPayloadWriteLoop(stride, done, true)
			p.Link(regular)
		}
		g.emitPayloadWriteLoop(stride, done, false)
	}
	p.Link(slow)
}

// emitStringPairs writes a prefix of pairs with lengths in [0,63].
// The count and budget have already been checked for the entire sequence.
// On a miss, leave the cursor, count and output at the first uncommitted
// string. In particular a short buffer can still fit the first of a pair.
func (g *encGenX64) emitStringPairs(done *x86_64.Label, rep bool) {
	p := g.p
	loop, tail := g.newLabel("plpair"), g.newLabel("pltail")
	p.CMPQ(int64(2), x86_64.R11)
	p.JB(tail)
	p.Link(loop)
	p.MOVQ(xPtr(x86_64.R10, 8), x86_64.RCX)
	p.MOVQ(xPtr(x86_64.R10, 24), x86_64.RDX)
	p.MOVQ(x86_64.RCX, x86_64.RAX)
	p.ORQ(x86_64.RDX, x86_64.RAX)
	p.CMPQ(int64(64), x86_64.RAX)
	p.JAE(tail)
	// Bounded lengths plus two uint32 prefixes cannot wrap the
	// unsigned position since RBX <= len(buf) <= MaxInt.
	p.LEAQ(xSib(x86_64.RCX, x86_64.RDX, 1, 8), x86_64.RAX)
	p.ADDQ(x86_64.RBX, x86_64.RAX)
	p.CMPQ(x86_64.R13, x86_64.RAX)
	p.JA(tail)
	p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 4), x86_64.RDI)
	if rep {
		// Preserve forward REP on rightward overlap. For these widths
		// the non-REP path already snapshots the entire source.
		p.MOVQ(x86_64.RDI, x86_64.RSI)
		p.SUBQ(xPtr(x86_64.R10, 0), x86_64.RSI)
		p.CMPQ(x86_64.RCX, x86_64.RSI)
		p.JB(tail)
		p.LEAQ(xSib(x86_64.RDI, x86_64.RCX, 1, 4), x86_64.RSI)
		p.SUBQ(xPtr(x86_64.R10, 16), x86_64.RSI)
		p.CMPQ(x86_64.RDX, x86_64.RSI)
		p.JB(tail)
	}
	p.MOVQ(x86_64.RAX, x86_64.RBX)
	// BMI2 and AVX512BW are both checked by hasMaskedBytes. A zero
	// mask skips every byte, including a nil source for an empty string.
	p.MOVQ(int64(-1), x86_64.RSI)
	p.Data([]byte{
		0xc4, 0xe2, 0xf0, 0xf5, 0xc6, // BZHI RCX, RSI, RAX
		0xc4, 0xe1, 0xfb, 0x92, 0xc8, // KMOVQ RAX, K1
		0xc4, 0xe2, 0xe8, 0xf5, 0xc6, // BZHI RDX, RSI, RAX
		0xc4, 0xe1, 0xfb, 0x92, 0xd0, // KMOVQ RAX, K2
	})
	// Keep both header and payload stores in wire order. The second
	// source may itself refer to bytes written by the first string.
	p.MOVQ(xPtr(x86_64.R10, 0), x86_64.RSI)
	p.MOVL(x86_64.ECX, x86_64.EAX)
	p.BSWAPL(x86_64.EAX)
	p.MOVL(x86_64.EAX, xPtr(x86_64.RDI, -4))
	p.Data([]byte{
		0x62, 0xe1, 0x7f, 0xc9, 0x6f, 0x06, // VMOVDQU8 (RSI), ZMM16{K1}{Z}
		0x62, 0xe1, 0x7f, 0x49, 0x7f, 0x07, // VMOVDQU8 ZMM16, (RDI){K1}
	})
	p.LEAQ(xSib(x86_64.RDI, x86_64.RCX, 1, 4), x86_64.RDI)
	p.MOVQ(xPtr(x86_64.R10, 16), x86_64.RSI)
	p.BSWAPL(x86_64.EDX)
	p.MOVL(x86_64.EDX, xPtr(x86_64.RDI, -4))
	p.Data([]byte{
		0x62, 0xe1, 0x7f, 0xca, 0x6f, 0x0e, // VMOVDQU8 (RSI), ZMM17{K2}{Z}
		0x62, 0xe1, 0x7f, 0x4a, 0x7f, 0x0f, // VMOVDQU8 ZMM17, (RDI){K2}
	})
	p.ADDQ(int64(32), x86_64.R10)
	p.SUBQ(int64(2), x86_64.R11)
	p.CMPQ(int64(2), x86_64.R11)
	p.JAE(loop)
	p.TESTQ(x86_64.R11, x86_64.R11)
	p.JZ(done)
	p.Link(tail)
}

func (g *encGenX64) emitPayloadWriteLoop(stride int64, done *x86_64.Label, rep bool) {
	p := g.p
	if x64MaskedBytes && stride == 16 {
		g.emitStringPairs(done, rep)
	}
	loop := g.newLabel("plwrite")
	p.Link(loop)
	p.MOVQ(xPtr(x86_64.R10, 8), x86_64.RCX)
	p.MOVQ(xPtr(x86_64.R10, 0), x86_64.RSI)
	p.LEAQ(xSib(x86_64.RBX, x86_64.RCX, 1, 4), x86_64.RDX)
	p.CMPQ(x86_64.R13, x86_64.RDX)
	p.JA(g.lNoMem)
	p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 4), x86_64.RDI)
	p.MOVL(x86_64.ECX, x86_64.EAX)
	p.BSWAPL(x86_64.EAX)
	p.MOVL(x86_64.EAX, xPtr(x86_64.RDI, -4))
	p.MOVQ(x86_64.RDX, x86_64.RBX)
	if x64MaskedBytes {
		g.emitMaskedBytes(rep, false)
	} else if rep {
		p.Data([]byte{0xf3, 0xa4}) // REP MOVSB
	} else {
		emitFastCopyX64(p)
	}
	p.ADDQ(stride, x86_64.R10)
	p.SUBQ(int64(1), x86_64.R11)
	p.JNZ(loop)
	p.JMP(done)
}

func (g *encGenX64) emitInstr(in encInstr) {
	p := g.p
	switch in.op {
	case eNop:
		return
	case eHalt:
		g.flushAll()
		p.JMP(g.lDone)
	case eGoto:
		g.flushAll()
		p.JMP(g.lbl[in.to])
	case eIfHasBuf:
		g.flushAll()
		p.TESTQ(x86_64.R12, x86_64.R12)
		p.JNZ(g.lbl[in.to])
	case eSizeConst:
		if fitsInt32(g.bufOff + in.iv) {
			g.bufOff += in.iv
		} else {
			g.flushBuf()
			if fitsInt32(in.iv) {
				p.ADDQ(in.iv, x86_64.RBX)
			} else {
				p.MOVQ(in.iv, x86_64.RAX)
				p.ADDQ(x86_64.RAX, x86_64.RBX)
			}
		}
	case eSizeDyn:
		if !fitsInt32(g.wpOff + 8) {
			g.flushWP()
		}
		p.MOVQ(xPtr(x86_64.R8, int32(g.wpOff+8)), x86_64.RAX)
		switch in.iv {
		case 1:
		case 2:
			p.SHLQ(1, x86_64.RAX)
		case 4:
			p.SHLQ(2, x86_64.RAX)
		case 8:
			p.SHLQ(3, x86_64.RAX)
		default:
			p.IMULQ(in.iv, x86_64.RAX, x86_64.RAX)
		}
		p.ADDQ(x86_64.RAX, x86_64.RBX)
	case eSizeCheck:
		need := g.bufOff + in.iv
		if !fitsInt32(need) {
			g.flushBuf()
			need = in.iv
		}
		p.LEAQ(xPtr(x86_64.RBX, int32(need)), x86_64.RAX)
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(g.lNoMem)
	case eWriteByte:
		if !fitsInt32(g.bufOff + 1) {
			g.flushBuf()
		}
		p.MOVB(in.iv&0xff, xSib(x86_64.R12, x86_64.RBX, 1, int32(g.bufOff)))
		g.bufOff += 1
	case eWriteHdr:
		if !fitsInt32(g.bufOff + 3) {
			g.flushBuf()
		}
		p.MOVB(int64(in.uv)&0xff, xSib(x86_64.R12, x86_64.RBX, 1, int32(g.bufOff)))
		idBE := ((in.iv & 0xff) << 8) | ((in.iv >> 8) & 0xff)
		p.MOVW(idBE, xSib(x86_64.R12, x86_64.RBX, 1, int32(g.bufOff+1)))
		g.bufOff += 3
	case eWriteZero32:
		if !fitsInt32(g.bufOff + 4) {
			g.flushBuf()
		}
		p.MOVL(int64(0), xSib(x86_64.R12, x86_64.RBX, 1, int32(g.bufOff)))
		g.bufOff += 4
	case eWriteScalar:
		if !fitsInt32(g.wpOff) {
			g.flushWP()
		}
		if !fitsInt32(g.bufOff + in.iv) {
			g.flushBuf()
		}
		wo := int32(g.wpOff)
		bo := int32(g.bufOff)
		switch in.iv {
		case 1:
			p.MOVB(xPtr(x86_64.R8, wo), x86_64.AL)
			p.MOVB(x86_64.AL, xSib(x86_64.R12, x86_64.RBX, 1, bo))
			g.bufOff += 1
		case 2:
			p.MOVW(xPtr(x86_64.R8, wo), x86_64.AX)
			p.ROLW(8, x86_64.AX)
			p.MOVW(x86_64.AX, xSib(x86_64.R12, x86_64.RBX, 1, bo))
			g.bufOff += 2
		case 4:
			p.MOVL(xPtr(x86_64.R8, wo), x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
			p.MOVL(x86_64.EAX, xSib(x86_64.R12, x86_64.RBX, 1, bo))
			g.bufOff += 4
		case 8:
			p.MOVQ(xPtr(x86_64.R8, wo), x86_64.RAX)
			p.BSWAPQ(x86_64.RAX)
			p.MOVQ(x86_64.RAX, xSib(x86_64.R12, x86_64.RBX, 1, bo))
			g.bufOff += 8
		}
	case eWriteEnum:
		if !fitsInt32(g.wpOff) {
			g.flushWP()
		}
		if !fitsInt32(g.bufOff + 4) {
			g.flushBuf()
		}
		p.MOVL(xPtr(x86_64.R8, int32(g.wpOff)), x86_64.EAX)
		p.BSWAPL(x86_64.EAX)
		p.MOVL(x86_64.EAX, xSib(x86_64.R12, x86_64.RBX, 1, int32(g.bufOff)))
		g.bufOff += 4
	case eWriteFieldScalarAt:
		wireSize := int64(in.aux)
		if wireSize == 5 { // enum: 4B wire from low 32 bits of Go int64
			wireSize = 4
		}
		fieldOff := g.wpOff + in.iv
		if !fitsInt32(fieldOff) {
			g.flushWP()
			fieldOff = in.iv
		}
		if !fitsInt32(g.bufOff + 3 + wireSize) {
			g.flushBuf()
		}
		tag := int64(uint32(in.uv) & 0xff)
		id := int64((uint32(in.uv) >> 8) & 0xffff)
		hdr24 := tag | (((id >> 8) & 0xff) << 8) | ((id & 0xff) << 16)
		bo := int32(g.bufOff)
		var srcReg x86_64.Register64
		var srcDisp int32
		if fitsInt32(fieldOff) {
			srcReg = x86_64.R8
			srcDisp = int32(fieldOff)
		} else {
			p.MOVQ(fieldOff, x86_64.RDX)
			p.ADDQ(x86_64.R8, x86_64.RDX)
			srcReg = x86_64.RDX
			srcDisp = 0
		}
		p.MOVL(hdr24, xSib(x86_64.R12, x86_64.RBX, 1, bo))
		switch wireSize {
		case 1:
			p.MOVB(xPtr(srcReg, srcDisp), x86_64.AL)
			p.MOVB(x86_64.AL, xSib(x86_64.R12, x86_64.RBX, 1, bo+3))
		case 2:
			p.MOVW(xPtr(srcReg, srcDisp), x86_64.AX)
			p.ROLW(8, x86_64.AX)
			p.MOVW(x86_64.AX, xSib(x86_64.R12, x86_64.RBX, 1, bo+3))
		case 4:
			p.MOVL(xPtr(srcReg, srcDisp), x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
			p.MOVL(x86_64.EAX, xSib(x86_64.R12, x86_64.RBX, 1, bo+3))
		case 8:
			p.MOVQ(xPtr(srcReg, srcDisp), x86_64.RAX)
			p.BSWAPQ(x86_64.RAX)
			p.MOVQ(x86_64.RAX, xSib(x86_64.R12, x86_64.RBX, 1, bo+3))
		}
		g.bufOff += 3 + wireSize
	case eWriteStr:
		g.flushBuf()
		if !fitsInt32(g.wpOff + 8) {
			g.flushWP()
		}
		lNoCopy := g.newLabel("wsnc")
		lCopy := g.newLabel("wscopy")
		lAfter := g.newLabel("wsafter")
		lRes := g.newLabel("wsres")
		p.MOVQ(xPtr(x86_64.R8, int32(g.wpOff)), x86_64.RSI)   // src
		p.MOVQ(xPtr(x86_64.R8, int32(g.wpOff+8)), x86_64.RCX) // len
		p.LEAQ(xSib(x86_64.RBX, x86_64.RCX, 1, 4), x86_64.RAX)
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(g.lNoMem)
		p.MOVL(x86_64.ECX, x86_64.EAX)
		p.BSWAPL(x86_64.EAX)
		p.MOVL(x86_64.EAX, xSib(x86_64.R12, x86_64.RBX, 1, 0))
		p.ADDQ(int64(4), x86_64.RBX)
		p.TESTQ(x86_64.RCX, x86_64.RCX)
		p.JZ(lAfter)
		p.CMPQ(int64(4096), x86_64.RCX)
		p.JAE(lNoCopy)
		p.Link(lCopy)
		p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RDI)
		p.ADDQ(x86_64.RCX, x86_64.RBX)
		g.emitInlineCopy(x86_64.RDI, x86_64.RSI, x86_64.RCX)
		p.JMP(lAfter)
		p.Link(lNoCopy)
		p.CMPQ(int64(0), xPtr(x86_64.R15, vm.EncOffHasNoCopy))
		p.JE(lCopy)
		p.MOVQ(x86_64.RCX, xPtr(x86_64.R15, vm.EncOffArg1))
		p.MOVQ(x86_64.RSI, xPtr(x86_64.R15, vm.EncOffArg2))
		g.emitVMExit(vm.ExitWriteNoCopy, lRes)
		p.Link(lRes)
		g.emitLoadCtx()
		p.Link(lAfter)
	case eWritePrimSlice:
		g.flushBuf()
		if !fitsInt32(g.wpOff + 8) {
			g.flushWP()
		}
		lNil := g.newLabel("psnil")
		lDone := g.newLabel("psdone")
		lLoop := g.newLabel("psloop")
		p.LEAQ(xPtr(x86_64.RBX, 5), x86_64.RAX)
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(g.lNoMem)
		p.MOVB(int64(in.uv)&0xff, xSib(x86_64.R12, x86_64.RBX, 1, 0))
		p.ADDQ(int64(1), x86_64.RBX)
		p.MOVQ(xPtr(x86_64.R8, int32(g.wpOff)), x86_64.RSI)
		p.TESTQ(x86_64.RSI, x86_64.RSI)
		p.JZ(lNil)
		p.MOVQ(xPtr(x86_64.R8, int32(g.wpOff+8)), x86_64.RCX) // cnt
		p.MOVL(x86_64.ECX, x86_64.EAX)
		p.BSWAPL(x86_64.EAX)
		p.MOVL(x86_64.EAX, xSib(x86_64.R12, x86_64.RBX, 1, 0))
		p.ADDQ(int64(4), x86_64.RBX)
		p.TESTQ(x86_64.RCX, x86_64.RCX)
		p.JZ(lDone)
		p.MOVQ(x86_64.RCX, x86_64.RDX)
		switch in.iv {
		case 2:
			p.SHLQ(1, x86_64.RDX)
		case 4:
			p.SHLQ(2, x86_64.RDX)
		case 8:
			p.SHLQ(3, x86_64.RDX)
		}
		p.LEAQ(xSib(x86_64.RBX, x86_64.RDX, 1, 0), x86_64.RAX)
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(g.lNoMem)
		p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RDI)
		p.ADDQ(x86_64.RDX, x86_64.RBX)
		if in.iv == 1 {
			g.emitInlineCopy(x86_64.RDI, x86_64.RSI, x86_64.RCX)
		} else if in.iv == 8 || (in.iv == 4 && in.aux == 0) || in.iv == 2 {
			emitSIMDBswapX64(p, g.newLabel, in.iv)
		} else {
			p.Link(lLoop)
			p.MOVL(xPtr(x86_64.RSI, 0), x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
			p.MOVL(x86_64.EAX, xPtr(x86_64.RDI, 0))
			p.ADDQ(int64(8), x86_64.RSI)
			p.ADDQ(int64(4), x86_64.RDI)
			p.SUBQ(int64(1), x86_64.RCX)
			p.JNZ(lLoop)
		}
		p.JMP(lDone)
		p.Link(lNil)
		p.MOVL(int64(0), xSib(x86_64.R12, x86_64.RBX, 1, 0))
		p.ADDQ(int64(4), x86_64.RBX)
		p.Link(lDone)
	case eSeek:
		if fitsInt32(g.wpOff + in.iv) {
			g.wpOff += in.iv
		} else {
			g.flushWP()
			if fitsInt32(in.iv) {
				g.wpOff = in.iv
			} else {
				p.MOVQ(in.iv, x86_64.RAX)
				p.ADDQ(x86_64.RAX, x86_64.R8)
			}
		}
	case ePush:
		g.flushAll()
		if g.slot != 0 {
			off := vm.EncOffInlineStack + int32(g.slot-1)*vm.EncFrameSize
			p.MOVQ(x86_64.R8, xPtr(x86_64.R15, off+vm.EncFrameWP))
			return
		}
		lRetry := g.newLabel("epretry")
		lOk := g.newLabel("epok")
		lRel := g.newLabel("eprel")
		p.Link(lRetry)
		p.CMPQ(xPtr(x86_64.R15, vm.EncOffStackCap), x86_64.R9)
		p.JB(lOk)
		g.emitVMExit(vm.ExitGrowStack, lRel)
		p.Link(lRel)
		g.emitLoadCtx()
		p.JMP(lRetry)
		p.Link(lOk)
		g.emitLoadEncStackBase(x86_64.RAX)
		p.MOVQ(x86_64.R9, x86_64.RDX)
		p.SHLQ(4, x86_64.RDX)
		p.MOVQ(x86_64.R8, xSib(x86_64.RAX, x86_64.RDX, 1, vm.EncFrameWP))
		p.ADDQ(int64(1), x86_64.R9)
	case ePop:
		g.flushAll()
		if g.slot != 0 {
			off := vm.EncOffInlineStack + int32(g.slot-1)*vm.EncFrameSize
			p.MOVQ(xPtr(x86_64.R15, off+vm.EncFrameWP), x86_64.R8)
			return
		}
		p.SUBQ(int64(1), x86_64.R9)
		g.emitLoadEncStackBase(x86_64.RAX)
		p.MOVQ(x86_64.R9, x86_64.RDX)
		p.SHLQ(4, x86_64.RDX)
		p.MOVQ(xSib(x86_64.RAX, x86_64.RDX, 1, vm.EncFrameWP), x86_64.R8)
	case eDeref:
		if !fitsInt32(g.wpOff) {
			g.flushWP()
		}
		p.MOVQ(xPtr(x86_64.R8, int32(g.wpOff)), x86_64.R8)
		g.wpOff = 0
	case eIfNil:
		g.flushAll()
		if in.uv == int32(defs.T_string) || in.uv == int32(defs.T_binary) {
			g.emitPayloadLoop(in)
		}
		p.CMPQ(int64(0), xPtr(x86_64.R8, 0))
		p.JE(g.lbl[in.to])
	case eIfEqImm:
		g.flushAll()
		switch in.uv {
		case 1:
			p.MOVZBQ(xPtr(x86_64.R8, 0), x86_64.RAX)
		case 2:
			p.MOVZWQ(xPtr(x86_64.R8, 0), x86_64.RAX)
		case 4:
			p.MOVL(xPtr(x86_64.R8, 0), x86_64.EAX)
		case 8:
			p.MOVQ(xPtr(x86_64.R8, 0), x86_64.RAX)
		}
		if fitsInt32(in.iv) {
			p.CMPQ(in.iv, x86_64.RAX)
		} else {
			p.MOVQ(in.iv, x86_64.RDX)
			p.CMPQ(x86_64.RDX, x86_64.RAX)
		}
		p.JE(g.lbl[in.to])
	case eIfEqStr:
		g.flushAll()
		lit := []byte(in.str)
		g.ir.strLit = append(g.ir.strLit, lit)
		lNot := g.newLabel("strneq")
		p.MOVQ(xPtr(x86_64.R8, 8), x86_64.RCX)
		p.CMPQ(int64(len(lit)), x86_64.RCX)
		p.JNE(lNot)
		if len(lit) == 0 {
			p.JMP(g.lbl[in.to])
		} else {
			lCmp := g.newLabel("strcmp")
			p.MOVQ(xPtr(x86_64.R8, 0), x86_64.RSI)
			p.MOVQ(uintptr(unsafe.Pointer(&lit[0])), x86_64.RDI)
			p.Link(lCmp)
			p.MOVB(xPtr(x86_64.RSI, 0), x86_64.AL)
			p.CMPB(xPtr(x86_64.RDI, 0), x86_64.AL)
			p.JNE(lNot)
			p.ADDQ(int64(1), x86_64.RSI)
			p.ADDQ(int64(1), x86_64.RDI)
			p.SUBQ(int64(1), x86_64.RCX)
			p.JNZ(lCmp)
			p.JMP(g.lbl[in.to])
		}
		p.Link(lNot)
	case eListIfEmpty:
		g.flushAll()
		if in.uv == int32(defs.T_string) || in.uv == int32(defs.T_binary) {
			g.emitPayloadLoop(in)
		}
		p.CMPQ(int64(0), xPtr(x86_64.R8, 8))
		p.JE(g.lbl[in.to])
	case eListBegin:
		g.flushAll()
		if g.slot != 0 {
			off := vm.EncOffInlineStack + int32(g.slot-1)*vm.EncFrameSize
			p.MOVQ(x86_64.R8, xPtr(x86_64.R15, off+vm.EncFrameWP))
			p.MOVQ(xPtr(x86_64.R8, 8), x86_64.RCX)
			p.MOVQ(x86_64.RCX, xPtr(x86_64.R15, off+vm.EncFrameLn))
			p.MOVQ(xPtr(x86_64.R8, 0), x86_64.R8)
			return
		}
		lRetry := g.newLabel("lbretry")
		lOk := g.newLabel("lbok")
		lRel := g.newLabel("lbrel")
		p.Link(lRetry)
		p.CMPQ(xPtr(x86_64.R15, vm.EncOffStackCap), x86_64.R9)
		p.JB(lOk)
		g.emitVMExit(vm.ExitGrowStack, lRel)
		p.Link(lRel)
		g.emitLoadCtx()
		p.JMP(lRetry)
		p.Link(lOk)
		g.emitLoadEncStackBase(x86_64.RAX)
		p.MOVQ(x86_64.R9, x86_64.RDX)
		p.SHLQ(4, x86_64.RDX)
		p.MOVQ(x86_64.R8, xSib(x86_64.RAX, x86_64.RDX, 1, vm.EncFrameWP))
		p.MOVQ(xPtr(x86_64.R8, 8), x86_64.RCX)
		p.MOVQ(x86_64.RCX, xSib(x86_64.RAX, x86_64.RDX, 1, vm.EncFrameLn))
		p.ADDQ(int64(1), x86_64.R9)
		p.MOVQ(xPtr(x86_64.R8, 0), x86_64.R8)
	case eListNext:
		g.flushAll()
		lDone := g.newLabel("lndone")
		lRes := g.newLabel("lnres")
		if g.slot != 0 {
			off := vm.EncOffInlineStack + int32(g.slot-1)*vm.EncFrameSize + vm.EncFrameLn
			p.SUBQ(int64(1), xPtr(x86_64.R15, off))
			p.JZ(lDone)
		} else {
			p.LEAQ(xPtr(x86_64.R9, -1), x86_64.RDX)
			p.SHLQ(4, x86_64.RDX)
			g.emitLoadEncStackBase(x86_64.RAX)
			p.MOVQ(xSib(x86_64.RAX, x86_64.RDX, 1, vm.EncFrameLn), x86_64.RCX)
			p.SUBQ(int64(1), x86_64.RCX)
			p.JZ(lDone)
			p.MOVQ(x86_64.RCX, xSib(x86_64.RAX, x86_64.RDX, 1, vm.EncFrameLn))
		}
		p.ADDQ(in.iv, x86_64.R8)
		p.SUBQ(int64(1), xPtr(x86_64.R15, vm.EncOffLoopBudget))
		p.JNZ(g.lbl[in.to])
		g.emitVMExit(vm.ExitYield, lRes)
		p.Link(lRes)
		g.emitLoadCtx()
		p.JMP(g.lbl[in.to])
		p.Link(lDone)
	case eMeasureMap, eEncodeMap, eMapList:
		exit := int64(vm.ExitMeasureMap)
		switch in.op {
		case eEncodeMap:
			exit = vm.ExitEncodeMap
		case eMapList:
			exit = vm.ExitMapList
		}
		g.flushAll()
		var done *x86_64.Label
		if emitStringMapX64 != nil && in.op != eMapList && g.ir.maps[in.iv].fast == mapFastStrStr {
			done = emitStringMapX64(g, in.op == eMeasureMap)
		} else if emitSlotMapX64 != nil && in.op != eMapList {
			done = emitSlotMapX64(g, g.ir.maps[in.iv], in.op == eMeasureMap)
		}
		lRes := g.newLabel("mmres")
		p.MOVQ(in.iv, xPtr(x86_64.R15, vm.EncOffArg0))
		g.emitVMExit(exit, lRes)
		p.Link(lRes)
		g.emitLoadCtx()
		if done != nil {
			p.Link(done)
		}
	case eEncodeDefer:
		g.flushAll()
		lRes := g.newLabel("edres")
		p.MOVQ(in.iv, xPtr(x86_64.R15, vm.EncOffArg0))
		g.emitVMExit(vm.ExitEncodeDefer, lRes)
		p.Link(lRes)
		g.emitLoadCtx()
	case eCheckUnique:
		g.flushAll()
		lRes := g.newLabel("cures")
		p.MOVQ(in.iv, xPtr(x86_64.R15, vm.EncOffArg0))
		p.MOVQ(xPtr(x86_64.R8, 8), x86_64.RAX)
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.EncOffArg1))
		p.MOVQ(xPtr(x86_64.R8, 0), x86_64.RAX)
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.EncOffArg2))
		g.emitVMExit(vm.ExitCheckUnique, lRes)
		p.Link(lRes)
		g.emitLoadCtx()
	}
}

// --- AMD64 Leaf-Frame Decoder Codegen ---
// Reserved (NEVER touched): RSP, RBP (FP), R14 (g), XMM15.
// Dedicated: R15=CTX, R12=BUF, R13=BLEN, RBX=IC, R8=WP, R9=OBJ(ObjOff<<32|ObjIdx), R10=TAG, R11=FID.

type x64SwitchTab struct {
	ref  *x86_64.Label
	tgts []*x86_64.Label
	tags []byte
}

// Fuse a field switch with its type checks only when every entry has
// the same unknown-field handler. Zero is STOP, so it can also mark a
// hole in the dense table. Sparse cases must have distinct, sorted IDs.
func (ir *decIR) canCombineTags(pc int) bool {
	if pc == 0 || pc+1 >= len(ir.ins) || ir.ins[pc-1].op != dStructReadHdr || ir.ins[pc+1].op != dSkipField {
		return false
	}
	in := ir.ins[pc]
	targets := in.sw
	if in.op == dSparseSwitch {
		n := len(in.sw) / 2
		if n == 0 || len(in.sw) != n*2 {
			return false
		}
		targets = in.sw[n:]
		for i, id := range in.sw[:n] {
			if id < 0 || id > 65535 || targets[i] < 0 || (i != 0 && id <= in.sw[i-1]) {
				return false
			}
		}
	}
	for _, t := range targets {
		if t < 0 {
			continue
		}
		if t >= len(ir.ins)-1 {
			return false
		}
		next := ir.ins[t]
		if next.op != dCheckTag || next.to != pc+1 || next.uv <= 0 || next.uv > 255 {
			return false
		}
	}
	return true
}

// Keep required-field marking and every other body instruction. Only
// bypass the checked tag and an optional unconditional jump.
func (ir *decIR) checkedBody(t int) int {
	if next := ir.ins[t+1]; next.op == dGoto {
		return next.to
	}
	return t + 1
}

type decGenX64 struct {
	localTags bool
	packed    bool
	p         *x86_64.Program
	ir        *decIR
	lStart    *x86_64.Label
	lbl       []*x86_64.Label
	lDone     *x86_64.Label
	lEOF      *x86_64.Label
	lTypeErr  *x86_64.Label
	lOverErr  *x86_64.Label
	lErrOut   *x86_64.Label
	tabs      []x64SwitchTab
}

func (g *decGenX64) newLabel(prefix string) *x86_64.Label {
	return x86_64.CreateLabel(prefix)
}

func emitDecoderAMD64(ir *decIR) ([]byte, error) {
	return emitDecoderAMD64Mode(ir, packedDecode)
}

// Production and diagnostics share emitDecoderAMD64. Request false
// explicitly only for the oversized-image fallback or an ABI comparison.
func emitDecoderAMD64Mode(ir *decIR, packed bool) ([]byte, error) {
	p := x86_64.DefaultArch.CreateProgram()
	p.Reserve(len(ir.ins), 80, 4)
	defer p.Free()

	g := &decGenX64{
		packed:    packed,
		localTags: packed && decodeLocalTags(ir.ins),
		p:         p,
		ir:        ir,
		lStart:    x86_64.CreateLabel("_dstart"),
		lbl:       make([]*x86_64.Label, len(ir.ins)+1),
		lDone:     x86_64.CreateLabel("_ddone"),
		lEOF:      x86_64.CreateLabel("_deof"),
		lTypeErr:  x86_64.CreateLabel("_dtypeerr"),
		lOverErr:  x86_64.CreateLabel("_dovererr"),
		lErrOut:   x86_64.CreateLabel("_derrout"),
	}
	ensure := func(pc int) {
		if pc >= 0 && pc <= len(ir.ins) && g.lbl[pc] == nil {
			g.lbl[pc] = x86_64.CreateLabel("_dir")
		}
	}
	for pc, in := range ir.ins {
		switch in.op {
		case dDenseSwitch, dSparseSwitch:
			checked := ir.canCombineTags(pc)
			targets := in.sw
			if in.op == dSparseSwitch {
				targets = targets[len(targets)/2:]
			}
			for _, t := range targets {
				if t >= 0 {
					if checked {
						t = ir.checkedBody(t)
					}
					ensure(t)
				}
			}
		default:
			if in.isBranch() {
				ensure(in.to)
			}
		}
	}

	p.Link(g.lStart)
	g.emitLoadCtx()

	// Folding a table can leave entire tag stubs without any incoming
	// edge. A jump has no fallthrough, and every target has a label.
	fall := true
	for pc, in := range ir.ins {
		if g.lbl[pc] != nil {
			p.Link(g.lbl[pc])
			fall = true
		}
		if fall {
			g.emitInstr(pc, in)
			fall = in.op != dGoto
		}
	}
	if g.lbl[len(ir.ins)] != nil {
		p.Link(g.lbl[len(ir.ins)])
	}

	p.Link(g.lDone)
	g.emitFinalCtx()
	p.XORL(x86_64.EAX, x86_64.EAX)
	p.RET()

	p.Link(g.lEOF)
	p.MOVQ(int64(vm.ErrEOF), xPtr(x86_64.R15, vm.DecOffErrCode))
	p.JMP(g.lErrOut)

	p.Link(g.lTypeErr)
	p.MOVQ(int64(vm.ErrTypeMismatch), xPtr(x86_64.R15, vm.DecOffErrCode))
	p.JMP(g.lErrOut)

	p.Link(g.lOverErr)
	p.MOVQ(int64(vm.ErrOversizedAlloc), xPtr(x86_64.R15, vm.DecOffErrCode))

	p.Link(g.lErrOut)
	g.emitFinalCtx()
	p.MOVL(int64(vm.ExitError), x86_64.EAX)
	p.RET()

	// Link relative jump tables.
	for _, tab := range g.tabs {
		if len(tab.tags) > 0 {
			p.Data(tab.tags)
		}
		p.Link(tab.ref)
		for _, t := range tab.tgts {
			p.Delta32(t, tab.ref)
		}
	}

	code := p.Assemble(0)
	// The packed program uses 32-bit relative code offsets. Never publish
	// an oversized image or a potentially truncated resume address.
	if packed && len(code) > math.MaxInt32 {
		return emitDecoderAMD64Mode(ir, false)
	}
	return code, nil
}

// The only consumers of the wire tag are the dispatch path and
// ExitSkipField. Verify every incoming edge so that a callback or a
// retry can never separate the producer from a consumer.
func decodeLocalTags(ins []decInstr) bool {
	edge := func(from decOp, to int, fallthroughEdge bool) bool {
		if to < 0 || to > len(ins) {
			return false
		}
		if to == len(ins) {
			return true
		}
		switch ins[to].op {
		case dDenseSwitch, dSparseSwitch:
			return from == dStructReadHdr && fallthroughEdge
		case dCheckTag:
			return from == dDenseSwitch || from == dSparseSwitch
		case dSkipField:
			return from == dDenseSwitch || from == dSparseSwitch || from == dCheckTag || from == dStructReadHdr
		}
		return true
	}
	if !edge(dNop, 0, false) {
		return false
	}
	for pc, in := range ins {
		if in.op != dGoto && in.op != dHalt && !edge(in.op, pc+1, true) {
			return false
		}
		switch in.op {
		case dSparseSwitch, dDenseSwitch:
			targets := in.sw
			if in.op == dSparseSwitch {
				targets = targets[len(targets)/2:]
			}
			for _, to := range targets {
				if to >= 0 && !edge(in.op, to, false) {
					return false
				}
			}
		default:
			if in.isBranch() && !edge(in.op, in.to, false) {
				return false
			}
		}
	}
	return true
}

var decLoadX64 fixedX64

func (g *decGenX64) emitLoadCtx() {
	decLoadX64.emit(g.p, func(p *x86_64.Program) {
		p.MOVQ(x86_64.RDI, x86_64.R15)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffBufPtr), x86_64.R12)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffBufLen), x86_64.R13)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffIC), x86_64.RBX)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffWP), x86_64.R8)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffObjIdx), x86_64.R9)
	})
	if !g.localTags {
		g.p.MOVQ(xPtr(x86_64.R15, vm.DecOffTag), x86_64.R10)
	}
}

const (
	saveDecodeTag = 1 << iota
	saveDecodeWP
)

var decSaveX64 [4]fixedX64

func (g *decGenX64) emitFinalCtx() {
	if g.packed {
		// Final returns only consume IC and the separate error slots.
		// Pending pointer records already carry their own destinations.
		g.p.MOVQ(x86_64.RBX, xPtr(x86_64.R15, vm.DecOffIC))
		return
	}
	g.emitSaveCtx(saveDecodeTag | saveDecodeWP)
}

func (g *decGenX64) emitSaveCtx(mask int) {
	decSaveX64[mask].emit(g.p, func(p *x86_64.Program) {
		p.MOVQ(x86_64.RBX, xPtr(x86_64.R15, vm.DecOffIC))
		if mask&saveDecodeWP != 0 {
			p.MOVQ(x86_64.R8, xPtr(x86_64.R15, vm.DecOffWP))
		}
		p.MOVQ(x86_64.R9, xPtr(x86_64.R15, vm.DecOffObjIdx))
		if mask&saveDecodeTag != 0 {
			p.MOVQ(x86_64.R10, xPtr(x86_64.R15, vm.DecOffTag))
		}
	})
}

func (g *decGenX64) decodeSaveMask(exit int64, pc int) int {
	mask := saveDecodeTag | saveDecodeWP
	if g.localTags && exit != vm.ExitSkipField {
		mask &^= saveDecodeTag
	}
	switch exit {
	case vm.ExitDerefAlloc:
		// Go always installs a new cursor unless it also decodes a
		// deferred child, in which case the old cursor must survive.
		if !g.ir.derefTypes[g.ir.ins[pc].iv].deferred {
			mask &^= saveDecodeWP
		}
	case vm.ExitAllocSlice:
		// Go installs WP before decoding any elements in the JIT. If
		// count is zero or Go consumed the whole list, require a pop
		// before any use of the old WP. Errors never resume.
		next := pc + 1
		ins := g.ir.ins
		if next < len(ins) && ins[next].op == dListIfZero {
			next = ins[next].to
		}
		if next >= 0 && next < len(ins) && ins[next].op == dPop {
			mask &^= saveDecodeWP
		}
	}
	return mask
}

func (g *decGenX64) emitVMExit(exitCode int64, resumeLbl *x86_64.Label) {
	g.emitDecodeExit(exitCode, resumeLbl, -1)
}

// A normal exit returns only machine integers. The low byte is the VM
// status, the next three bytes carry an optional static descriptor, and
// the upper word holds the program-relative offset after branch relaxation.
// Large descriptors retain the ordinary context protocol at this site.
func (g *decGenX64) emitDecodeExit(exitCode int64, resumeLbl *x86_64.Label, pc int) {
	// A descriptor exit carries its source IR index. Other exits have no
	// compile-time descriptor and use -1, preserving dynamic Arg0 stores.
	var desc int64
	if pc >= 0 {
		desc = g.ir.ins[pc].iv
	}
	p := g.p
	packed := g.packed && uint64(desc) < 1<<24 && uint64(exitCode) < 1<<8
	if pc >= 0 && !packed {
		p.MOVQ(desc, xPtr(x86_64.R15, vm.DecOffArg0))
	}
	if exitCode == vm.ExitAllocSlice {
		p.MOVQ(x86_64.RCX, xPtr(x86_64.R15, vm.DecOffArg1))
	}
	if packed {
		g.emitSaveCtx(g.decodeSaveMask(exitCode, pc))
		p.Data([]byte{0x48, 0xb8}) // movabs imm64, %rax
		p.Packed(resumeLbl, g.lStart, uint32(desc<<8|exitCode))
		p.RET()
		return
	}
	p.LEAQ(x86_64.Ref(resumeLbl), x86_64.RAX)
	p.LEAQ(x86_64.Ref(g.lStart), x86_64.RDX)
	p.SUBQ(x86_64.RDX, x86_64.RAX)
	p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.DecOffResumeOff))
	g.emitSaveCtx(saveDecodeTag | saveDecodeWP)
	p.MOVL(exitCode, x86_64.EAX)
	p.RET()
}

func (g *decGenX64) emitCheckAvail(n int32) {
	p := g.p
	p.LEAQ(xPtr(x86_64.RBX, n), x86_64.RAX)
	p.CMPQ(x86_64.R13, x86_64.RAX)
	p.JA(g.lEOF)
}

func (g *decGenX64) emitCheckWriteCap(retryLbl *x86_64.Label) {
	p := g.p
	lOk := g.newLabel("wcok")
	lRel := g.newLabel("wcrel")
	p.MOVQ(xPtr(x86_64.R15, vm.DecOffWriteLen), x86_64.RAX)
	p.CMPQ(xPtr(x86_64.R15, vm.DecOffWriteCap), x86_64.RAX)
	p.JB(lOk)
	p.MOVQ(int64(0), xPtr(x86_64.R15, vm.DecOffArg0))
	p.MOVQ(int64(1), xPtr(x86_64.R15, vm.DecOffArg1))
	g.emitVMExit(vm.ExitFlushSlab, lRel)
	p.Link(lRel)
	g.emitLoadCtx()
	p.JMP(retryLbl)
	p.Link(lOk)
}

var decWriteTargetX64 fixedX64

func (g *decGenX64) emitWriteTarget() {
	decWriteTargetX64.emit(g.p, func(p *x86_64.Program) {
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffWriteLen), x86_64.RAX)
		p.LEAQ(xPtr(x86_64.R15, vm.DecOffInlineWrites), x86_64.RDX)
		p.SHLQ(4, x86_64.RAX)
		p.ADDQ(x86_64.RAX, x86_64.RDX)
		p.MOVQ(x86_64.R9, xPtr(x86_64.RDX, vm.PtrWriteObjIdx))
	})
}

// emitAppendPtrWrite appends PtrWrite{R9(ObjIdx,ObjOff), srcFlag, srcOff32}. Clobbers RAX, RDX.
func (g *decGenX64) emitAppendPtrWrite(srcFlag uint32, srcOffReg x86_64.Register32) {
	p := g.p
	g.emitWriteTarget()
	p.MOVL(int64(srcFlag), xPtr(x86_64.RDX, vm.PtrWriteSrcFlag))
	p.MOVL(srcOffReg, xPtr(x86_64.RDX, vm.PtrWriteSrcOff))
	p.ADDQ(int64(1), xPtr(x86_64.R15, vm.DecOffWriteLen))
}

// emitAppendPtrWriteReg appends PtrWrite{R9(ObjIdx,ObjOff), srcFlagReg, srcOffReg}. Clobbers RAX, RDX.
func (g *decGenX64) emitAppendPtrWriteReg(srcFlagReg, srcOffReg x86_64.Register32) {
	p := g.p
	g.emitWriteTarget()
	p.MOVL(srcFlagReg, xPtr(x86_64.RDX, vm.PtrWriteSrcFlag))
	p.MOVL(srcOffReg, xPtr(x86_64.RDX, vm.PtrWriteSrcOff))
	p.ADDQ(int64(1), xPtr(x86_64.R15, vm.DecOffWriteLen))
}

// emitStoreScalarAt stores AL/AX/EAX/RAX (goSize=1,2,4,8) to [R8 + off]. Clobbers RDX if off doesn't fit int32.
func (g *decGenX64) emitStoreScalarAt(goSize, off int64) {
	p := g.p
	base := x86_64.R8
	disp := int32(0)
	if fitsInt32(off) {
		disp = int32(off)
	} else {
		p.MOVQ(off, x86_64.RDX)
		p.ADDQ(x86_64.R8, x86_64.RDX)
		base = x86_64.RDX
	}
	switch goSize {
	case 1:
		p.MOVB(x86_64.AL, xPtr(base, disp))
	case 2:
		p.MOVW(x86_64.AX, xPtr(base, disp))
	case 4:
		p.MOVL(x86_64.EAX, xPtr(base, disp))
	case 8:
		p.MOVQ(x86_64.RAX, xPtr(base, disp))
	}
}

// Go bounds-checks the frame, including the optional dynamic payload.
// Check all headers and STOP before writing any scalars. R12 shifts by
// the payload length once per pass, so the remaining offsets are static.
func emitDecodeLeafAMD64(fields []defs.Field) ([]byte, decodeLeaf) {
	p := x86_64.DefaultArch.CreateProgram()
	defer p.Free()
	g := decGenX64{p: p}
	miss := x86_64.CreateLabel("_leaf_miss")
	p.MOVQ(xPtr(x86_64.RDI, 0), x86_64.R12)
	p.MOVQ(xPtr(x86_64.RDI, 8), x86_64.R8)
	var leaf decodeLeaf
	var off int32
	for _, f := range fields {
		// Even a final boolean has a payload byte after the 3-byte header.
		id := int64(f.ID)
		header := int64(f.Type.Tag()) | (id&255)<<16 | (id>>8)<<8
		p.MOVL(xPtr(x86_64.R12, off), x86_64.EAX)
		p.ANDL(0xffffff, x86_64.EAX)
		p.CMPL(header, x86_64.EAX)
		p.JNE(miss)
		off += 3
		if f.Type.T == defs.T_string || f.Type.T == defs.T_binary {
			leaf.binary = f.Type.T == defs.T_binary
			leaf.lenOff = int(off)
			leaf.fieldOff = uintptr(f.F)
			p.ADDQ(xPtr(x86_64.RDI, 16), x86_64.R12)
			off += 4
		} else {
			off += int32(fixedWireSize[f.Type.Tag()])
		}
	}
	p.CMPB(0, xPtr(x86_64.R12, off))
	p.JNE(miss)
	leaf.minSize = int(off) + 1
	if leaf.lenOff != 0 {
		p.MOVQ(xPtr(x86_64.RDI, 0), x86_64.R12)
	}
	off = 0
	for _, f := range fields {
		off += 3
		if f.Type.T == defs.T_string || f.Type.T == defs.T_binary {
			p.ADDQ(xPtr(x86_64.RDI, 16), x86_64.R12)
			off += 4
			continue
		}
		aux := int32(fixedWireSize[f.Type.Tag()])
		if f.Type.T == defs.T_enum {
			aux = 5
		}
		off += g.emitScalarLoadStore(decInstr{iv: int64(f.F), aux: aux}, xPtr(x86_64.R12, off))
	}
	p.XORL(x86_64.EAX, x86_64.EAX)
	p.RET()
	p.Link(miss)
	p.MOVL(1, x86_64.EAX)
	p.RET()
	return p.Assemble(0), leaf
}

func (g *decGenX64) emitScalarLoadStore(in decInstr, src x86_64.MemoryOperand) int32 {
	p := g.p
	wireSize := int64(in.aux)
	isEnum := false
	if in.aux == 5 {
		wireSize = 4
		isEnum = true
	}
	goSize := wireSize
	if isEnum {
		goSize = 8
	}
	switch {
	case wireSize == 1:
		p.MOVB(src, x86_64.AL)
	case wireSize == 2:
		p.MOVW(src, x86_64.AX)
		p.ROLW(8, x86_64.AX)
	case wireSize == 4 && !isEnum:
		p.MOVL(src, x86_64.EAX)
		p.BSWAPL(x86_64.EAX)
	case wireSize == 4 && isEnum:
		p.MOVL(src, x86_64.EAX)
		p.BSWAPL(x86_64.EAX)
		p.MOVSLQ(x86_64.EAX, x86_64.RAX)
	case wireSize == 8:
		p.MOVQ(src, x86_64.RAX)
		p.BSWAPQ(x86_64.RAX)
	}
	g.emitStoreScalarAt(goSize, in.iv)
	return int32(wireSize)
}

func (g *decGenX64) emitInlineCopy(dst, src, length x86_64.Register64) {
	if dst != x86_64.RDI {
		g.p.MOVQ(dst, x86_64.RDI)
	}
	if src != x86_64.RSI {
		g.p.MOVQ(src, x86_64.RSI)
	}
	if length != x86_64.RCX {
		g.p.MOVQ(length, x86_64.RCX)
	}
	emitFastCopyX64(g.p)
}

func (g *decGenX64) emitLoadDecStackBase(dst x86_64.Register64) {
	p := g.p
	lHave := g.newLabel("dhstk")
	p.MOVQ(xPtr(x86_64.R15, vm.DecOffStackPtr), dst)
	p.TESTQ(dst, dst)
	p.JNZ(lHave)
	p.LEAQ(xPtr(x86_64.R15, vm.DecOffInlineStack), dst)
	p.Link(lHave)
}

// emitTopFrameAddr puts top DecFrame address into RDX. Clobbers RAX, RDX.
func (g *decGenX64) emitTopFrameAddr() {
	p := g.p
	p.MOVQ(xPtr(x86_64.R15, vm.DecOffST), x86_64.RAX)
	p.SUBQ(int64(1), x86_64.RAX)
	p.LEAQ(xSib(x86_64.RAX, x86_64.RAX, 2, 0), x86_64.RAX) // 3*(ST-1)
	p.SHLQ(3, x86_64.RAX)                                  // 24*(ST-1)
	g.emitLoadDecStackBase(x86_64.RDX)
	p.ADDQ(x86_64.RAX, x86_64.RDX)
}

func (g *decGenX64) emitInstr(pc int, in decInstr) {
	p := g.p
	switch in.op {
	case dNop:
		return
	case dHalt:
		p.JMP(g.lDone)
	case dGoto:
		p.JMP(g.lbl[in.to])
	case dScalar:
		g.emitCheckAvail(int32(in.iv))
		switch in.iv {
		case 1:
			p.MOVB(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.AL)
			p.MOVB(x86_64.AL, xPtr(x86_64.R8, 0))
		case 2:
			p.MOVW(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.AX)
			p.ROLW(8, x86_64.AX)
			p.MOVW(x86_64.AX, xPtr(x86_64.R8, 0))
		case 4:
			p.MOVL(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
			p.MOVL(x86_64.EAX, xPtr(x86_64.R8, 0))
		case 8:
			p.MOVQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RAX)
			p.BSWAPQ(x86_64.RAX)
			p.MOVQ(x86_64.RAX, xPtr(x86_64.R8, 0))
		}
		p.ADDQ(in.iv, x86_64.RBX)
	case dEnum:
		g.emitCheckAvail(4)
		p.MOVL(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.EAX)
		p.BSWAPL(x86_64.EAX)
		p.MOVSLQ(x86_64.EAX, x86_64.RAX)
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R8, 0))
		p.ADDQ(int64(4), x86_64.RBX)
	case dScalarAt:
		wireSize := int64(in.uv)
		goSize := wireSize
		if in.aux == 1 {
			goSize = 8
		}
		g.emitCheckAvail(int32(wireSize))
		switch {
		case wireSize == 1:
			p.MOVB(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.AL)
		case wireSize == 2:
			p.MOVW(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.AX)
			p.ROLW(8, x86_64.AX)
		case wireSize == 4 && in.aux == 0:
			p.MOVL(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
		case wireSize == 4 && in.aux == 1:
			p.MOVL(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
			p.MOVSLQ(x86_64.EAX, x86_64.RAX)
		case wireSize == 8:
			p.MOVQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RAX)
			p.BSWAPQ(x86_64.RAX)
		}
		g.emitStoreScalarAt(goSize, in.iv)
		p.ADDQ(wireSize, x86_64.RBX)
	case dScalarPtr:
		goSize := in.iv
		if in.aux == 1 {
			goSize = 8
		}
		align := goSize
		lRetry := g.newLabel("spretry")
		lHas := g.newLabel("sphas")
		lRel := g.newLabel("sprel")
		p.Link(lRetry)
		g.emitCheckAvail(int32(in.iv))
		g.emitCheckWriteCap(lRetry)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffSlabPos), x86_64.RCX)
		if align > 1 {
			p.ADDQ(align-1, x86_64.RCX)
			p.ANDQ(^(align - 1), x86_64.RCX)
		}
		p.LEAQ(xPtr(x86_64.RCX, int32(goSize)), x86_64.RDX)
		p.CMPQ(xPtr(x86_64.R15, vm.DecOffSlabCap), x86_64.RDX)
		p.JBE(lHas)
		p.MOVQ(goSize, xPtr(x86_64.R15, vm.DecOffArg0))
		p.MOVQ(align, xPtr(x86_64.R15, vm.DecOffArg1))
		g.emitVMExit(vm.ExitFlushSlab, lRel)
		p.Link(lRel)
		g.emitLoadCtx()
		p.JMP(lRetry)
		p.Link(lHas)
		p.MOVQ(x86_64.RDX, xPtr(x86_64.R15, vm.DecOffSlabPos))
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffSlabPtr), x86_64.RDI)
		p.ADDQ(x86_64.RCX, x86_64.RDI)
		switch {
		case in.iv == 1:
			p.MOVB(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.AL)
			p.MOVB(x86_64.AL, xPtr(x86_64.RDI, 0))
		case in.iv == 2:
			p.MOVW(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.AX)
			p.ROLW(8, x86_64.AX)
			p.MOVW(x86_64.AX, xPtr(x86_64.RDI, 0))
		case in.iv == 4 && in.aux == 0:
			p.MOVL(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
			p.MOVL(x86_64.EAX, xPtr(x86_64.RDI, 0))
		case in.iv == 4 && in.aux == 1:
			p.MOVL(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
			p.MOVSLQ(x86_64.EAX, x86_64.RAX)
			p.MOVQ(x86_64.RAX, xPtr(x86_64.RDI, 0))
		case in.iv == 8:
			p.MOVQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RAX)
			p.BSWAPQ(x86_64.RAX)
			p.MOVQ(x86_64.RAX, xPtr(x86_64.RDI, 0))
		}
		p.ADDQ(in.iv, x86_64.RBX)
		g.emitAppendPtrWrite(vm.SrcSlab, x86_64.ECX)
	case dStr:
		isBin := in.aux&1 != 0
		isNoCopy := in.aux&2 != 0
		lRetry := g.newLabel("dsretry")
		lZero := g.newLabel("dszero")
		lDone := g.newLabel("dsdone")
		p.Link(lRetry)
		g.emitCheckAvail(4)
		g.emitCheckWriteCap(lRetry)
		p.MOVL(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.ECX)
		p.BSWAPL(x86_64.ECX)
		p.MOVSLQ(x86_64.ECX, x86_64.RCX) // len
		p.TESTQ(x86_64.RCX, x86_64.RCX)
		p.JS(g.lOverErr)
		p.LEAQ(xSib(x86_64.RBX, x86_64.RCX, 1, 4), x86_64.RAX)
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(g.lEOF)
		p.TESTQ(x86_64.RCX, x86_64.RCX)
		p.JZ(lZero)

		if isNoCopy {
			p.LEAQ(xPtr(x86_64.RBX, 4), x86_64.RSI) // bufOff
			p.MOVQ(x86_64.RCX, xPtr(x86_64.R8, 8))
			if isBin {
				p.MOVQ(x86_64.RCX, xPtr(x86_64.R8, 16))
			}
			p.MOVQ(x86_64.RAX, x86_64.RBX)
			g.emitAppendPtrWrite(vm.SrcBuf, x86_64.ESI)
			p.JMP(lDone)
		} else {
			lCheckSlab := g.newLabel("dschk")
			lLargeRes := g.newLabel("dslres")
			lHas := g.newLabel("dshas")
			lRel := g.newLabel("dsrel")
			p.CMPQ(int64(defaultSlabSize/2), x86_64.RCX)
			p.JBE(lCheckSlab)
			p.MOVQ(x86_64.RCX, xPtr(x86_64.R15, vm.DecOffArg0))
			if isBin {
				p.MOVQ(int64(1), xPtr(x86_64.R15, vm.DecOffArg1))
			} else {
				p.MOVQ(int64(0), xPtr(x86_64.R15, vm.DecOffArg1))
			}
			g.emitVMExit(vm.ExitAllocLargeStr, lLargeRes)
			p.Link(lLargeRes)
			g.emitLoadCtx()
			p.JMP(lDone)

			p.Link(lCheckSlab)
			p.MOVQ(xPtr(x86_64.R15, vm.DecOffSlabPos), x86_64.RSI)
			p.LEAQ(xSib(x86_64.RSI, x86_64.RCX, 1, 0), x86_64.RDX)
			p.CMPQ(xPtr(x86_64.R15, vm.DecOffSlabCap), x86_64.RDX)
			p.JBE(lHas)
			p.MOVQ(x86_64.RCX, xPtr(x86_64.R15, vm.DecOffArg0))
			p.MOVQ(int64(1), xPtr(x86_64.R15, vm.DecOffArg1))
			g.emitVMExit(vm.ExitFlushSlab, lRel)
			p.Link(lRel)
			g.emitLoadCtx()
			p.JMP(lRetry)

			p.Link(lHas)
			p.MOVQ(x86_64.RDX, xPtr(x86_64.R15, vm.DecOffSlabPos))
			p.MOVQ(x86_64.RCX, xPtr(x86_64.R8, 8))
			if isBin {
				p.MOVQ(x86_64.RCX, xPtr(x86_64.R8, 16))
			}
			// Append ptr write before emitInlineCopy clobbers RSI/RDI/RCX!
			g.emitAppendPtrWrite(vm.SrcSlab, x86_64.ESI)
			p.MOVQ(xPtr(x86_64.R15, vm.DecOffSlabPtr), x86_64.RDI)
			p.ADDQ(x86_64.RSI, x86_64.RDI)                         // dst = SlabPtr + slabOff
			p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 4), x86_64.RSI) // src = BufPtr + IC + 4
			p.LEAQ(xSib(x86_64.RBX, x86_64.RCX, 1, 4), x86_64.RBX) // advance IC
			g.emitInlineCopy(x86_64.RDI, x86_64.RSI, x86_64.RCX)
			p.JMP(lDone)
		}

		p.Link(lZero)
		p.ADDQ(int64(4), x86_64.RBX)
		p.MOVQ(int64(0), xPtr(x86_64.R8, 8))
		p.XORL(x86_64.ECX, x86_64.ECX)
		if isBin {
			p.MOVQ(int64(0), xPtr(x86_64.R8, 16))
			g.emitAppendPtrWrite(vm.SrcZeroSlice, x86_64.ECX)
		} else {
			g.emitAppendPtrWrite(vm.SrcNil, x86_64.ECX)
		}
		p.Link(lDone)
	case dStrPtr:
		lRetry := g.newLabel("dsprtry")
		lHasStr := g.newLabel("dsphstr")
		lRelStr := g.newLabel("dsprstr")
		lZero := g.newLabel("dspzero")
		lHasSlab := g.newLabel("dsphslb")
		lRelSlab := g.newLabel("dsprslb")
		lDone := g.newLabel("dspdone")

		p.Link(lRetry)
		g.emitCheckAvail(4)
		g.emitCheckWriteCap(lRetry)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffStrSlabPos), x86_64.R11)
		p.LEAQ(xPtr(x86_64.R11, 16), x86_64.RDX)
		p.CMPQ(xPtr(x86_64.R15, vm.DecOffStrSlabCap), x86_64.RDX)
		p.JBE(lHasStr)
		g.emitVMExit(vm.ExitFlushStrSlab, lRelStr)
		p.Link(lRelStr)
		g.emitLoadCtx()
		p.JMP(lRetry)

		p.Link(lHasStr)
		p.MOVL(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.ECX)
		p.BSWAPL(x86_64.ECX)
		p.MOVSLQ(x86_64.ECX, x86_64.RCX) // len
		p.TESTQ(x86_64.RCX, x86_64.RCX)
		p.JS(g.lOverErr)
		p.LEAQ(xSib(x86_64.RBX, x86_64.RCX, 1, 4), x86_64.RAX)
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(g.lEOF)
		p.TESTQ(x86_64.RCX, x86_64.RCX)
		p.JZ(lZero)

		lCheckSlabPtr := g.newLabel("dspchk")
		lLargePtrRes := g.newLabel("dsplres")
		p.CMPQ(int64(defaultSlabSize/2), x86_64.RCX)
		p.JBE(lCheckSlabPtr)
		p.MOVQ(x86_64.RCX, xPtr(x86_64.R15, vm.DecOffArg0))
		p.MOVQ(int64(2), xPtr(x86_64.R15, vm.DecOffArg1))
		g.emitVMExit(vm.ExitAllocLargeStr, lLargePtrRes)
		p.Link(lLargePtrRes)
		g.emitLoadCtx()
		p.JMP(lDone)

		p.Link(lCheckSlabPtr)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffSlabPos), x86_64.RSI)
		p.LEAQ(xSib(x86_64.RSI, x86_64.RCX, 1, 0), x86_64.RDX)
		p.CMPQ(xPtr(x86_64.R15, vm.DecOffSlabCap), x86_64.RDX)
		p.JBE(lHasSlab)
		p.MOVQ(x86_64.RCX, xPtr(x86_64.R15, vm.DecOffArg0))
		p.MOVQ(int64(1), xPtr(x86_64.R15, vm.DecOffArg1))
		g.emitVMExit(vm.ExitFlushSlab, lRelSlab)
		p.Link(lRelSlab)
		g.emitLoadCtx()
		p.JMP(lRetry)

		p.Link(lHasSlab)
		p.MOVQ(x86_64.RDX, xPtr(x86_64.R15, vm.DecOffSlabPos))
		p.LEAQ(xPtr(x86_64.R11, 16), x86_64.RDX)
		p.MOVQ(x86_64.RDX, xPtr(x86_64.R15, vm.DecOffStrSlabPos))
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffStrSlabPtr), x86_64.RDI)
		p.ADDQ(x86_64.R11, x86_64.RDI)
		p.MOVQ(x86_64.RCX, xPtr(x86_64.RDI, 8))
		p.SHLQ(4, x86_64.R11)
		p.ORQ(int64(vm.SrcStrSlot), x86_64.R11)
		g.emitAppendPtrWriteReg(x86_64.R11d, x86_64.ESI)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffSlabPtr), x86_64.RDI)
		p.ADDQ(x86_64.RSI, x86_64.RDI)
		p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 4), x86_64.RSI)
		p.LEAQ(xSib(x86_64.RBX, x86_64.RCX, 1, 4), x86_64.RBX)
		g.emitInlineCopy(x86_64.RDI, x86_64.RSI, x86_64.RCX)
		p.JMP(lDone)

		p.Link(lZero)
		p.LEAQ(xPtr(x86_64.R11, 16), x86_64.RDX)
		p.MOVQ(x86_64.RDX, xPtr(x86_64.R15, vm.DecOffStrSlabPos))
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffStrSlabPtr), x86_64.RDI)
		p.ADDQ(x86_64.R11, x86_64.RDI)
		p.MOVQ(int64(0), xPtr(x86_64.RDI, 8))
		p.ADDQ(int64(4), x86_64.RBX)
		p.SHLQ(4, x86_64.R11)
		p.ORQ(int64(vm.SrcStrSlotEmpty), x86_64.R11)
		p.XORL(x86_64.ECX, x86_64.ECX)
		g.emitAppendPtrWriteReg(x86_64.R11d, x86_64.ECX)
		p.Link(lDone)
	case dPrimList:
		wireSize := in.iv
		goSize := wireSize
		if in.aux == 1 {
			goSize = 8
		}
		align := goSize
		lRetry := g.newLabel("plretry")
		lTagOk := g.newLabel("pltagok")
		lZero := g.newLabel("plzero")
		lHas := g.newLabel("plhas")
		lRel := g.newLabel("plrel")
		lLoop := g.newLabel("plloop")
		lDone := g.newLabel("pldone")

		p.Link(lRetry)
		g.emitCheckAvail(5)
		g.emitCheckWriteCap(lRetry)
		p.MOVZBQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RAX)
		p.CMPQ(int64(in.uv)&0xff, x86_64.RAX)
		p.JE(lTagOk)
		p.MOVQ(int64(in.uv)&0xff, xPtr(x86_64.R15, vm.DecOffArg0))
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.DecOffArg1))
		p.JMP(g.lTypeErr)
		p.Link(lTagOk)

		p.MOVL(xSib(x86_64.R12, x86_64.RBX, 1, 1), x86_64.ECX)
		p.BSWAPL(x86_64.ECX)
		p.MOVSLQ(x86_64.ECX, x86_64.RCX) // cnt
		p.TESTQ(x86_64.RCX, x86_64.RCX)
		p.JS(g.lOverErr)
		p.JZ(lZero)

		// Wire bytes = cnt * wireSize -> check IC + 5 + wireBytes <= BLEN.
		p.MOVQ(x86_64.RCX, x86_64.RAX)
		switch wireSize {
		case 2:
			p.SHLQ(1, x86_64.RAX)
		case 4:
			p.SHLQ(2, x86_64.RAX)
		case 8:
			p.SHLQ(3, x86_64.RAX)
		}
		p.LEAQ(xSib(x86_64.RBX, x86_64.RAX, 1, 5), x86_64.RDX)
		p.CMPQ(x86_64.R13, x86_64.RDX)
		p.JA(g.lEOF)

		// Go bytes = cnt * goSize -> check slab capacity.
		p.MOVQ(x86_64.RCX, x86_64.RAX)
		switch goSize {
		case 2:
			p.SHLQ(1, x86_64.RAX)
		case 4:
			p.SHLQ(2, x86_64.RAX)
		case 8:
			p.SHLQ(3, x86_64.RAX)
		}
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffSlabPos), x86_64.RSI)
		if align > 1 {
			p.ADDQ(align-1, x86_64.RSI)
			p.ANDQ(^(align - 1), x86_64.RSI)
		}
		p.LEAQ(xSib(x86_64.RSI, x86_64.RAX, 1, 0), x86_64.RDX)
		p.CMPQ(xPtr(x86_64.R15, vm.DecOffSlabCap), x86_64.RDX)
		p.JBE(lHas)
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.DecOffArg0))
		p.MOVQ(align, xPtr(x86_64.R15, vm.DecOffArg1))
		g.emitVMExit(vm.ExitFlushSlab, lRel)
		p.Link(lRel)
		g.emitLoadCtx()
		p.JMP(lRetry)

		p.Link(lHas)
		p.MOVQ(x86_64.RDX, xPtr(x86_64.R15, vm.DecOffSlabPos))
		p.MOVQ(x86_64.RCX, xPtr(x86_64.R8, 8))
		p.MOVQ(x86_64.RCX, xPtr(x86_64.R8, 16))
		g.emitAppendPtrWrite(vm.SrcSlab, x86_64.ESI)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffSlabPtr), x86_64.RDI)
		p.ADDQ(x86_64.RSI, x86_64.RDI)                         // dst
		p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 5), x86_64.RSI) // src
		p.MOVQ(x86_64.RCX, x86_64.RAX)
		switch wireSize {
		case 2:
			p.SHLQ(1, x86_64.RAX)
		case 4:
			p.SHLQ(2, x86_64.RAX)
		case 8:
			p.SHLQ(3, x86_64.RAX)
		}
		p.LEAQ(xSib(x86_64.RBX, x86_64.RAX, 1, 5), x86_64.RBX) // advance IC
		if wireSize == 1 {
			g.emitInlineCopy(x86_64.RDI, x86_64.RSI, x86_64.RCX)
		} else if wireSize == 8 || (wireSize == 4 && in.aux == 0) || wireSize == 2 {
			emitSIMDBswapX64(p, g.newLabel, wireSize)
		} else {
			p.Link(lLoop)
			p.MOVL(xPtr(x86_64.RSI, 0), x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
			p.MOVSLQ(x86_64.EAX, x86_64.RAX)
			p.MOVQ(x86_64.RAX, xPtr(x86_64.RDI, 0))
			p.ADDQ(int64(4), x86_64.RSI)
			p.ADDQ(int64(8), x86_64.RDI)
			p.SUBQ(int64(1), x86_64.RCX)
			p.JNZ(lLoop)
		}
		p.JMP(lDone)

		p.Link(lZero)
		p.ADDQ(int64(5), x86_64.RBX)
		p.MOVQ(int64(0), xPtr(x86_64.R8, 8))
		p.MOVQ(int64(0), xPtr(x86_64.R8, 16))
		p.XORL(x86_64.ECX, x86_64.ECX)
		g.emitAppendPtrWrite(vm.SrcZeroSlice, x86_64.ECX)
		p.Link(lDone)
	case dSeek:
		if fitsInt32(in.iv) {
			p.ADDQ(in.iv, x86_64.R8)
		} else {
			p.MOVQ(in.iv, x86_64.RAX)
			p.ADDQ(x86_64.RAX, x86_64.R8)
		}
		p.MOVQ(uint64(in.iv)<<32, x86_64.RAX)
		p.ADDQ(x86_64.RAX, x86_64.R9)
	case dPush:
		lRetry := g.newLabel("dpretry")
		lOk := g.newLabel("dpok")
		lRel := g.newLabel("dprel")
		p.Link(lRetry)
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffST), x86_64.RAX)
		p.CMPQ(xPtr(x86_64.R15, vm.DecOffStackCap), x86_64.RAX)
		p.JB(lOk)
		g.emitVMExit(vm.ExitGrowStack, lRel)
		p.Link(lRel)
		g.emitLoadCtx()
		p.JMP(lRetry)
		p.Link(lOk)
		p.LEAQ(xSib(x86_64.RAX, x86_64.RAX, 2, 0), x86_64.RDX)
		p.SHLQ(3, x86_64.RDX)
		g.emitLoadDecStackBase(x86_64.RCX)
		p.ADDQ(x86_64.RDX, x86_64.RCX)
		p.MOVQ(x86_64.R8, xPtr(x86_64.RCX, vm.DecFrameWP))
		p.MOVQ(x86_64.R9, xPtr(x86_64.RCX, vm.DecFrameObjIdx))
		p.MOVQ(int64(0), xPtr(x86_64.RCX, vm.DecFrameCounter))
		p.ADDQ(int64(1), x86_64.RAX)
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.DecOffST))
	case dPop:
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffST), x86_64.RAX)
		p.SUBQ(int64(1), x86_64.RAX)
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.DecOffST))
		p.LEAQ(xSib(x86_64.RAX, x86_64.RAX, 2, 0), x86_64.RDX)
		p.SHLQ(3, x86_64.RDX)
		g.emitLoadDecStackBase(x86_64.RCX)
		p.ADDQ(x86_64.RDX, x86_64.RCX)
		p.MOVQ(xPtr(x86_64.RCX, vm.DecFrameWP), x86_64.R8)
		p.MOVQ(xPtr(x86_64.RCX, vm.DecFrameObjIdx), x86_64.R9)
	case dDerefAlloc:
		lRes := g.newLabel("dares")
		dd := &g.ir.derefTypes[in.iv]
		var done *x86_64.Label
		if dd.inArena && !dd.deferred {
			// Once Go allocates a typed group, subsequent slots need only
			// a queued pointer write. Existing pointers, repeated fields,
			// stash reuse and a full write queue take the normal exit.
			fallback := g.newLabel("arenaexit")
			done = g.newLabel("arenadone")
			p.MOVQ(xPtr(x86_64.R15, vm.DecOffArenaBase+8*int32(dd.arenaID)), x86_64.RSI)
			p.TESTQ(x86_64.RSI, x86_64.RSI)
			p.JZ(fallback)
			p.TESTL(int64(dd.arenaBit), xPtr(x86_64.R15, vm.DecOffArenaUsed))
			p.JNZ(fallback)
			p.CMPQ(int64(0), xPtr(x86_64.R8, 0))
			p.JNE(fallback)
			p.MOVQ(xPtr(x86_64.R15, vm.DecOffWriteLen), x86_64.RAX)
			p.CMPQ(xPtr(x86_64.R15, vm.DecOffWriteCap), x86_64.RAX)
			p.JAE(fallback)
			p.ORL(int64(dd.arenaBit), xPtr(x86_64.R15, vm.DecOffArenaUsed))
			obj := uint32(dd.arenaID) + 1
			p.MOVL(int64(dd.arenaOff), x86_64.ECX)
			g.emitAppendPtrWrite(vm.SrcArena|obj<<8, x86_64.ECX)
			p.LEAQ(xPtr(x86_64.RSI, int32(dd.arenaOff)), x86_64.R8)
			p.MOVQ(uint64(obj)|uint64(dd.arenaOff)<<32, x86_64.R9)
			p.JMP(done)
			p.Link(fallback)
		}
		g.emitDecodeExit(vm.ExitDerefAlloc, lRes, pc)
		p.Link(lRes)
		g.emitLoadCtx()
		if done != nil {
			p.Link(done)
		}
	case dAllocSlice:
		lTagOk := g.newLabel("astagok")
		lRes := g.newLabel("asres")
		g.emitCheckAvail(5)
		p.MOVZBQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RAX)
		p.CMPQ(int64(in.uv)&0xff, x86_64.RAX)
		p.JE(lTagOk)
		p.MOVQ(int64(in.uv)&0xff, xPtr(x86_64.R15, vm.DecOffArg0))
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.DecOffArg1))
		p.JMP(g.lTypeErr)
		p.Link(lTagOk)
		p.MOVL(xSib(x86_64.R12, x86_64.RBX, 1, 1), x86_64.ECX)
		p.BSWAPL(x86_64.ECX)
		p.MOVSLQ(x86_64.ECX, x86_64.RCX)
		p.TESTQ(x86_64.RCX, x86_64.RCX)
		p.JS(g.lOverErr)
		p.ADDQ(int64(5), x86_64.RBX)
		g.emitDecodeExit(vm.ExitAllocSlice, lRes, pc)
		p.Link(lRes)
		g.emitLoadCtx()
	case dListIfZero:
		g.emitTopFrameAddr()
		p.CMPQ(int64(0), xPtr(x86_64.RDX, vm.DecFrameCounter))
		p.JE(g.lbl[in.to])
	case dListNext:
		lDone := g.newLabel("dlndone")
		lRes := g.newLabel("dlnres")
		g.emitTopFrameAddr()
		p.MOVQ(xPtr(x86_64.RDX, vm.DecFrameCounter), x86_64.RCX)
		p.SUBQ(int64(1), x86_64.RCX)
		p.JZ(lDone)
		p.MOVQ(x86_64.RCX, xPtr(x86_64.RDX, vm.DecFrameCounter))
		p.ADDQ(in.iv, x86_64.R8)
		p.MOVQ(uint64(in.iv)<<32, x86_64.RAX)
		p.ADDQ(x86_64.RAX, x86_64.R9)
		p.SUBQ(int64(1), xPtr(x86_64.R15, vm.DecOffLoopBudget))
		p.JNZ(g.lbl[in.to])
		g.emitVMExit(vm.ExitYield, lRes)
		p.Link(lRes)
		g.emitLoadCtx()
		p.JMP(g.lbl[in.to])
		p.Link(lDone)
	case dStructReadHdr:
		g.emitCheckAvail(1)
		p.MOVZBQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.R10)
		p.ADDQ(int64(1), x86_64.RBX)
		p.TESTQ(x86_64.R10, x86_64.R10)
		p.JZ(g.lbl[in.to])
		g.emitCheckAvail(2)
		p.MOVZWQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.R11)
		p.ROLW(8, x86_64.R11w)
		p.ADDQ(int64(2), x86_64.RBX)
	case dBatchCheck:
		if fitsInt32(in.iv) {
			p.LEAQ(xPtr(x86_64.RBX, int32(in.iv)), x86_64.RAX)
		} else {
			p.MOVQ(in.iv, x86_64.RAX)
			p.ADDQ(x86_64.RBX, x86_64.RAX)
		}
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(g.lbl[in.to])
	case dExpectHdr:
		// Speculative 3B header check (page-boundary safe: check IC+3 <= BLEN before loading).
		p.LEAQ(xPtr(x86_64.RBX, 3), x86_64.RAX)
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(g.lbl[in.to])
		p.MOVZBQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RCX)
		p.CMPQ(int64(in.uv)&0xff, x86_64.RCX)
		p.JNE(g.lbl[in.to])
		p.MOVZWQ(xSib(x86_64.R12, x86_64.RBX, 1, 1), x86_64.RCX)
		idBE := int64(((uint64(in.iv) & 0xff) << 8) | ((uint64(in.iv) >> 8) & 0xff))
		p.CMPQ(idBE, x86_64.RCX)
		p.JNE(g.lbl[in.to])
		p.MOVQ(x86_64.RAX, x86_64.RBX)
	case dExpectScalarAt:
		tag := int64(in.uv) & 0xff
		fid := uint64(uint32(in.uv) >> 8)
		idBE := int64(((fid & 0xff) << 8) | ((fid >> 8) & 0xff))
		p.MOVZBQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RCX)
		p.CMPQ(tag, x86_64.RCX)
		p.JNE(g.lbl[in.to])
		p.MOVZWQ(xSib(x86_64.R12, x86_64.RBX, 1, 1), x86_64.RCX)
		p.CMPQ(idBE, x86_64.RCX)
		p.JNE(g.lbl[in.to])
		wireSize := g.emitScalarLoadStore(in, xSib(x86_64.R12, x86_64.RBX, 1, 3))
		p.ADDQ(3+int64(wireSize), x86_64.RBX)
	case dExpectStop:
		// Speculative 1B tSTOP (0x00) check.
		p.LEAQ(xPtr(x86_64.RBX, 1), x86_64.RAX)
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(g.lEOF)
		p.MOVZBQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RCX)
		p.TESTQ(x86_64.RCX, x86_64.RCX)
		p.JNZ(g.lbl[in.to])
		p.MOVQ(x86_64.RAX, x86_64.RBX)
	case dDenseSwitch:
		checked := g.ir.canCombineTags(pc)
		if checked && g.emitSmallSwitch(in) {
			break
		}
		lDef := g.newLabel("dswdef")
		tabRef := g.newLabel("dswtab")
		tgts := make([]*x86_64.Label, len(in.sw))
		var tags []byte
		if checked {
			tags = make([]byte, len(in.sw))
		}
		for i, t := range in.sw {
			if t < 0 {
				tgts[i] = lDef
			} else {
				if tags != nil {
					tags[i] = byte(g.ir.ins[t].uv)
					t = g.ir.checkedBody(t)
				}
				tgts[i] = g.lbl[t]
			}
		}
		g.tabs = append(g.tabs, x64SwitchTab{ref: tabRef, tgts: tgts, tags: tags})
		p.MOVQ(x86_64.R11, x86_64.RAX)
		if in.uv != 0 {
			p.SUBQ(int64(in.uv), x86_64.RAX)
		}
		p.CMPQ(int64(len(in.sw)), x86_64.RAX)
		p.JAE(lDef)
		p.LEAQ(x86_64.Ref(tabRef), x86_64.RDX)
		if tags != nil {
			p.CMPB(xSib(x86_64.RDX, x86_64.RAX, 1, -int32(len(tags))), x86_64.R10b)
			p.JNE(lDef)
		}
		p.MOVSLQ(xSib(x86_64.RDX, x86_64.RAX, 4, 0), x86_64.RCX)
		p.ADDQ(x86_64.RCX, x86_64.RDX)
		p.JMPQ(x86_64.RDX)
		p.Link(lDef)
	case dSparseSwitch:
		n := len(in.sw) / 2
		ids := in.sw[:n]
		tgts := in.sw[n:]
		lDef := g.newLabel("spdef")
		checked := g.ir.canCombineTags(pc)
		if checked {
			g.emitHeaderWord()
		}
		g.emitBinarySearch(ids, tgts, lDef, checked)
		p.Link(lDef)
	case dCheckTag:
		p.CMPQ(int64(in.uv)&0xff, x86_64.R10)
		p.JNE(g.lbl[in.to])
	case dSkipField:
		lRes := g.newLabel("skfres")
		g.emitVMExit(vm.ExitSkipField, lRes)
		p.Link(lRes)
		g.emitLoadCtx()
	case dSkipStruct:
		lRes := g.newLabel("sksres")
		g.emitVMExit(vm.ExitSkipStruct, lRes)
		p.Link(lRes)
		g.emitLoadCtx()
	case dInitDefault:
		lRes := g.newLabel("idres")
		g.emitDecodeExit(vm.ExitInitDefault, lRes, pc)
		p.Link(lRes)
		g.emitLoadCtx()
	case dReqInlineInit:
		g.emitTopFrameAddr()
		p.MOVQ(in.iv, x86_64.RAX)
		p.MOVQ(x86_64.RAX, xPtr(x86_64.RDX, vm.DecFrameCounter))
	case dReqInlineMark:
		g.emitTopFrameAddr()
		p.MOVQ(^(uint64(1) << uint(in.iv)), x86_64.RAX)
		p.ANDQ(x86_64.RAX, xPtr(x86_64.RDX, vm.DecFrameCounter))
	case dReqInlineCheck:
		lOk := g.newLabel("rqok")
		g.emitTopFrameAddr()
		p.MOVQ(xPtr(x86_64.RDX, vm.DecFrameCounter), x86_64.RAX)
		p.TESTQ(x86_64.RAX, x86_64.RAX)
		p.JZ(lOk)
		p.MOVQ(int64(in.uv), xPtr(x86_64.R15, vm.DecOffArg0))
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.DecOffArg1))
		p.MOVQ(int64(0), xPtr(x86_64.R15, vm.DecOffArg2))
		p.MOVQ(int64(vm.ErrMissingRequired), xPtr(x86_64.R15, vm.DecOffErrCode))
		p.JMP(g.lErrOut)
		p.Link(lOk)
	case dReqWideInit:
		p.MOVQ(in.iv, x86_64.RAX)
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, int32(vm.DecOffReqBits+int(in.uv)*8)))
	case dReqWideMark:
		p.MOVQ(^(uint64(1) << uint(in.iv)), x86_64.RAX)
		p.ANDQ(x86_64.RAX, xPtr(x86_64.R15, int32(vm.DecOffReqBits+int(in.uv)*8)))
	case dReqWideCheck:
		numWords := int(in.aux)
		lOk := g.newLabel("rwok")
		lFound := g.newLabel("rwfnd")
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffReqBits), x86_64.RAX)
		for w := 1; w < numWords; w++ {
			p.ORQ(xPtr(x86_64.R15, int32(vm.DecOffReqBits+w*8)), x86_64.RAX)
		}
		p.TESTQ(x86_64.RAX, x86_64.RAX)
		p.JZ(lOk)
		for w := 0; w < numWords; w++ {
			p.MOVQ(xPtr(x86_64.R15, int32(vm.DecOffReqBits+w*8)), x86_64.RAX)
			p.MOVQ(int64(w), x86_64.RCX)
			if w < numWords-1 {
				p.TESTQ(x86_64.RAX, x86_64.RAX)
				p.JNZ(lFound)
			}
		}
		p.Link(lFound)
		p.MOVQ(int64(in.uv), xPtr(x86_64.R15, vm.DecOffArg0))
		p.MOVQ(x86_64.RAX, xPtr(x86_64.R15, vm.DecOffArg1))
		p.MOVQ(x86_64.RCX, xPtr(x86_64.R15, vm.DecOffArg2))
		p.MOVQ(int64(vm.ErrMissingRequired), xPtr(x86_64.R15, vm.DecOffErrCode))
		p.JMP(g.lErrOut)
		p.Link(lOk)
	case dReqMultiInit:
		lRes := g.newLabel("rmires")
		g.emitDecodeExit(vm.ExitReqBitmapInit, lRes, pc)
		p.Link(lRes)
		g.emitLoadCtx()
	case dReqMultiMark:
		p.MOVQ(xPtr(x86_64.R15, vm.DecOffReqPtr), x86_64.RDX)
		p.MOVQ(^(uint64(1) << uint(in.iv)), x86_64.RAX)
		p.ANDQ(x86_64.RAX, xPtr(x86_64.RDX, in.uv*8))
	case dReqMultiCheck:
		lRes := g.newLabel("rmcres")
		g.emitDecodeExit(vm.ExitReqBitmapChk, lRes, pc)
		p.Link(lRes)
		g.emitLoadCtx()
	case dDecodeMap:
		lRes := g.newLabel("dmres")
		g.emitDecodeExit(vm.ExitDecodeMap, lRes, pc)
		p.Link(lRes)
		g.emitLoadCtx()
	case dDecodeDefer:
		lRes := g.newLabel("ddres")
		g.emitDecodeExit(vm.ExitDecodeDefer, lRes, pc)
		p.Link(lRes)
		g.emitLoadCtx()
	}
}

// R11 is the zero-extended ID. Preserve R10 for the generic skip path.
// The 24-bit value preserves the order of distinct field IDs.
func (g *decGenX64) emitHeaderWord() {
	g.p.SHLL(8, x86_64.R11d)
	g.p.ORL(x86_64.R10d, x86_64.R11d)
}
func (g *decGenX64) emitSwitchCase(id, target int, checked bool) {
	if checked {
		id = id<<8 | int(g.ir.ins[target].uv)
		target = g.ir.checkedBody(target)
	}
	g.p.CMPQ(int64(id), x86_64.R11)
	g.p.JE(g.lbl[target])
}

// A handful of fields can use the same direct comparisons as a leaf
// of the sparse search. No table or indirect jump is needed.
func (g *decGenX64) emitSmallSwitch(in decInstr) bool {
	count := 0
	for _, t := range in.sw {
		if t >= 0 {
			count++
			if count > 4 {
				return false
			}
		}
	}
	g.emitHeaderWord()
	for i, t := range in.sw {
		if t >= 0 {
			g.emitSwitchCase(int(in.uv)+i, t, true)
		}
	}
	return true
}

func (g *decGenX64) emitBinarySearch(ids, tgts []int, lDef *x86_64.Label, checked bool) {
	p := g.p
	if len(ids) <= 4 {
		for i, id := range ids {
			g.emitSwitchCase(id, tgts[i], checked)
		}
		p.JMP(lDef)
		return
	}
	mid := len(ids) / 2
	lRight := g.newLabel("spright")
	g.emitSwitchCase(ids[mid], tgts[mid], checked)
	p.JA(lRight)
	g.emitBinarySearch(ids[:mid], tgts[:mid], lDef, checked)
	p.Link(lRight)
	g.emitBinarySearch(ids[mid+1:], tgts[mid+1:], lDef, checked)
}
