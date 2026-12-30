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
	"unsafe"

	"github.com/cloudwego/frugal/internal/defs"
	"github.com/cloudwego/frugal/internal/jit/vm"
	x86_64 "github.com/cloudwego/frugal/internal/jit/x64"
)

// The table contains byte offsets, never pointers to Go maps. There is
// always an eight-byte control word before the first string. Thus offset
// zero terminates the sequence, even if slot zero was occupied.
// Plane 1 is a single legacy bucket, 2 a single split group.
type textOrder struct {
	offsets [256]uint64
	counts  [256]byte
}

var liveText textOrder
var textPlane uint8

func init() {
	plane := probeStringPlanes()
	if plane != 1 && plane != 2 {
		return
	}
	const stride = 16
	for bits := 1; bits < 256; bits++ {
		var order uint64
		for i := 7; i >= 0; i-- {
			if bits&(1<<i) != 0 {
				order = order<<8 | uint64(8+stride*i)
				liveText.counts[bits]++
			}
		}
		liveText.offsets[bits] = order
	}
	textPlane = plane
	emitStringMapX64 = (*encGenX64).emitStringGroup
}

// Write a preflighted string or binary payload. Clobbers RAX, RDX,
// RDI, RSI, RCX, XMM0..XMM3 and advances RBX.
func (g *encGenX64) emitPlaneString(base x86_64.Register64, off int32) {
	p := g.p
	p.MOVQ(xPtr(base, off), x86_64.RSI)
	p.MOVQ(xPtr(base, off+8), x86_64.RCX)
	p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 4), x86_64.RDI)
	p.MOVL(x86_64.ECX, x86_64.EAX)
	p.BSWAPL(x86_64.EAX)
	p.MOVL(x86_64.EAX, xPtr(x86_64.RDI, -4))
	p.LEAQ(xSib(x86_64.RBX, x86_64.RCX, 1, 4), x86_64.RBX)
	if x64MaskedBytes {
		g.emitMaskedBytes(x64HasFSRM, true)
	} else if x64HasFSRM {
		p.Data([]byte{0xf3, 0xa4}) // REP MOVSB
	} else {
		emitFastCopyX64(p)
	}
}

// R8 still points to the original map word on every edge. R10 is the
// bucket or group base and R11 the remaining nonzero key offsets. R9,
// R12, R13 and R15 may hold live parents in a short measurement.
func (g *encGenX64) emitStringGroup(measure bool) *x86_64.Label {
	p := g.p
	slow, done := g.newLabel("textSlow"), g.newLabel("textDone")
	const delta = int32(128)
	if !measure {
		p.CMPQ(int64(0), xPtr(x86_64.R15, vm.EncOffHasNoCopy))
		p.JNE(slow)
	}
	p.MOVQ(xPtr(x86_64.R8, 0), x86_64.RAX)
	p.TESTQ(x86_64.RAX, x86_64.RAX)
	p.JZ(slow)
	p.MOVQ(xPtr(x86_64.RAX, 0), x86_64.RCX)
	p.LEAQ(xPtr(x86_64.RCX, -1), x86_64.RDX)
	p.CMPQ(int64(7), x86_64.RDX)
	p.JA(slow)
	// dirLen must be zero on Swiss maps. A legacy map must not
	// have an old bucket array, overflow buckets or a resize in progress.
	p.CMPQ(int64(0), xPtr(x86_64.RAX, 24))
	p.JNE(slow)
	if textPlane == 1 {
		// Only the two iterator bits are permitted; B and noverflow are zero.
		p.MOVL(xPtr(x86_64.RAX, 8), x86_64.EDX)
		p.ANDL(int64(-4), x86_64.EDX)
		p.JNZ(slow)
	} else {
		p.CMPB(int64(0), xPtr(x86_64.RAX, 34))
		p.JNE(slow)
	}
	p.MOVQ(xPtr(x86_64.RAX, 16), x86_64.R10)
	p.TESTQ(x86_64.R10, x86_64.R10)
	p.JZ(slow)
	if textPlane == 1 {
		p.CMPQ(int64(0), xPtr(x86_64.R10, 264))
		p.JNE(slow)
	}
	p.MOVQ(xPtr(x86_64.R10, 0), x86_64.XMM0)
	if textPlane == 1 {
		// Saturating unsigned addition sets the high bit for tophash >= 5.
		p.MOVQ(int64(0x7b7b7b7b7b7b7b7b), x86_64.RAX)
		p.MOVQ(x86_64.RAX, x86_64.XMM1)
		p.PADDUSB(x86_64.XMM1, x86_64.XMM0)
	}
	p.PMOVMSKB(x86_64.XMM0, x86_64.EAX)
	if textPlane != 1 {
		p.XORL(int64(255), x86_64.EAX)
	}
	p.MOVQ(int64(uintptr(unsafe.Pointer(&liveText))), x86_64.RDX)
	p.CMPB(x86_64.CL, xSib(x86_64.RDX, x86_64.RAX, 1, int32(unsafe.Offsetof(liveText.counts))))
	p.JNE(slow)
	p.MOVQ(xSib(x86_64.RDX, x86_64.RAX, 8, 0), x86_64.R11)
	p.LEAQ(xSib(x86_64.RBX, x86_64.RCX, 8, 6), x86_64.RAX)
	loop := g.newLabel("textSize")
	if measure {
		p.Link(loop)
		p.MOVZBL(x86_64.R11b, x86_64.EDX)
		p.ADDQ(xSib(x86_64.R10, x86_64.RDX, 1, 8), x86_64.RAX)
		p.ADDQ(xSib(x86_64.R10, x86_64.RDX, 1, delta+8), x86_64.RAX)
		p.SHRQ(int64(8), x86_64.R11)
		p.JNZ(loop)
		p.MOVQ(x86_64.RAX, x86_64.RBX)
	} else {
		p.MOVQ(x86_64.R11, x86_64.XMM5)
		p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RSI)
		p.LEAQ(xSib(x86_64.R12, x86_64.R13, 1, 0), x86_64.RDI)
		p.Link(loop)
		p.MOVZBL(x86_64.R11b, x86_64.EDX)
		p.ADDQ(x86_64.R10, x86_64.RDX)
		for _, off := range []int32{0, delta} {
			p.MOVQ(xPtr(x86_64.RDX, off+8), x86_64.RCX)
			p.CMPQ(int64(4096), x86_64.RCX)
			p.JAE(slow)
			p.ADDQ(x86_64.RCX, x86_64.RAX)
			next := g.newLabel("textDisjoint")
			p.CMPQ(x86_64.RDI, xPtr(x86_64.RDX, off))
			p.JAE(next)
			p.ADDQ(xPtr(x86_64.RDX, off), x86_64.RCX)
			p.CMPQ(x86_64.RSI, x86_64.RCX)
			p.JA(slow)
			p.Link(next)
		}
		p.SHRQ(int64(8), x86_64.R11)
		p.JNZ(loop)
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(slow)
		// Replacing a Go exit with a native loop must not postpone
		// scheduling for an entire list of large groups. Charge one
		// budget unit per 256 bytes, including a partial block, and
		// reserve at least one for eListNext's decrement.
		p.SUBQ(x86_64.RBX, x86_64.RAX)
		p.ADDQ(int64(255), x86_64.RAX)
		p.SHRQ(int64(8), x86_64.RAX)
		p.CMPQ(xPtr(x86_64.R15, vm.EncOffLoopBudget), x86_64.RAX)
		p.JAE(slow)
		p.SUBQ(x86_64.RAX, xPtr(x86_64.R15, vm.EncOffLoopBudget))

		p.MOVQ(xPtr(x86_64.R8, 0), x86_64.RCX)
		p.MOVL(xPtr(x86_64.RCX, 0), x86_64.ECX)
		p.BSWAPL(x86_64.ECX)
		p.MOVW(int64(defs.T_string)*257, xSib(x86_64.R12, x86_64.RBX, 1, 0))
		p.MOVL(x86_64.ECX, xSib(x86_64.R12, x86_64.RBX, 1, 2))
		p.ADDQ(int64(6), x86_64.RBX)

		p.MOVQ(x86_64.R10, x86_64.XMM4)
		p.MOVQ(x86_64.XMM5, x86_64.R11)
		write := g.newLabel("textWrite")
		p.Link(write)
		p.MOVQ(x86_64.XMM4, x86_64.R10)
		p.MOVZBL(x86_64.R11b, x86_64.EDX)
		p.ADDQ(x86_64.RDX, x86_64.R10)
		g.emitPlaneString(x86_64.R10, 0)
		g.emitPlaneString(x86_64.R10, delta)
		p.SHRQ(int64(8), x86_64.R11)
		p.JNZ(write)
	}
	p.JMP(done)
	p.Link(slow)
	return done
}
