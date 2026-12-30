// Copyright 2026 CloudWeGo Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build linux && amd64 && gc && go1.26 && !go1.28 && !goexperiment.mapsplitgroup && !race && !asan && !msan && !appengine && !android && !purego

package codec

import (
	"runtime"
	"unsafe"

	"github.com/cloudwego/frugal/internal/defs"
	"github.com/cloudwego/frugal/internal/jit/vm"
	x86_64 "github.com/cloudwego/frugal/internal/jit/x64"
)

// Go 1.26.12 and 1.27.5 interleaved internal/runtime/maps.Map and the group for exactly
// map[string]string (cmd/compile/internal/reflectdata.MapGroupType).
// The runtime does not promise this private layout across versions.
type smallStringMap struct {
	used  uint64
	_     uintptr // seed
	group *struct {
		control [8]byte
		slots   [8]struct{ key, value string }
	}
	dirLen  int
	_       [2]byte // global depth and shift
	writing byte
}

func init() {
	if (runtime.Version() == "go1.26.12" || runtime.Version() == "go1.27.5") && probeStringGroup() {
		emitStringMapX64 = (*encGenX64).emitStringGroup
		if probeSlotLayouts() {
			emitSlotMapX64 = (*encGenX64).emitSlotMap
		}
	}
}

// Check slot order, occupancy and string headers against a map we own
// before generating any code that reads group data. Never follow a
// string's data pointer during the probe.
func probeStringGroup() bool {
	keys := [...]string{"a", "bb", "ccc", "dddd", "eeeee", "ffffff", "ggggggg", "hhhhhhhh"}
	m := make(map[string]string)
	h := *(**smallStringMap)(unsafe.Pointer(&m))
	for i, k := range keys {
		m[k] = keys[len(keys)-1-i]
		if h.used != uint64(i+1) || h.dirLen != 0 || h.writing != 0 || h.group == nil {
			return false
		}
		for j, c := range h.group.control {
			if (c&0x80 == 0) != (j <= i) {
				return false
			}
		}
		s := h.group.slots[i]
		v := keys[len(keys)-1-i]
		if len(s.key) != len(k) || unsafe.StringData(s.key) != unsafe.StringData(k) ||
			len(s.value) != len(v) || unsafe.StringData(s.value) != unsafe.StringData(v) {
			return false
		}
	}
	m["ninth"] = ""
	return h.dirLen != 0
}

// emitPackedStart sets R10 to the first slot and RCX to the verified
// entry count. Callers must not use the group past a VM exit.
func (g *encGenX64) emitPackedStart(measure bool, slow *x86_64.Label) {
	p := g.p
	var h smallStringMap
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
	p.CMPQ(int64(0), xPtr(x86_64.RAX, int32(unsafe.Offsetof(h.dirLen))))
	p.JNE(slow)
	p.CMPB(int64(0), xPtr(x86_64.RAX, int32(unsafe.Offsetof(h.writing))))
	p.JNE(slow)
	p.MOVQ(xPtr(x86_64.RAX, int32(unsafe.Offsetof(h.group))), x86_64.R10)
	p.TESTQ(x86_64.R10, x86_64.R10)
	p.JZ(slow)

	// SSE2 extracts the empty bits. For n packed slots the mask is
	// 256 - (1 << n), including n == 8. Deletion holes fail the test.
	p.MOVQ(xPtr(x86_64.R10, 0), x86_64.XMM0)
	p.PMOVMSKB(x86_64.XMM0, x86_64.EAX)
	p.MOVL(int64(1), x86_64.EDX)
	p.SHLL(x86_64.CL, x86_64.EDX)
	p.ADDL(x86_64.EDX, x86_64.EAX)
	p.CMPL(int64(256), x86_64.EAX)
	p.JNE(slow)

	p.ADDQ(int64(8), x86_64.R10)
}

// Write a preflighted string or binary payload. Clobbers RAX, RDX,
// RDI, RSI, RCX, XMM0..XMM3 and advances RBX.
func (g *encGenX64) emitCheckedString(base x86_64.Register64, off int32) {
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

// emitStringGroup handles one packed group of up to eight string pairs.
// R10 and R11 span alternating key/value headers. No pointer survives
// this instruction. All fallback edges precede any writes or cursor changes.
func (g *encGenX64) emitStringGroup(measure bool) *x86_64.Label {
	p := g.p
	slow, done := g.newLabel("smslow"), g.newLabel("smdone")
	g.emitPackedStart(measure, slow)
	p.MOVQ(x86_64.RCX, x86_64.R11)
	p.SHLQ(int64(5), x86_64.R11)
	p.ADDQ(x86_64.R10, x86_64.R11)
	p.LEAQ(xSib(x86_64.RBX, x86_64.RCX, 8, 6), x86_64.RAX)
	loop := g.newLabel("smlen")
	if measure {
		p.Link(loop)
		p.ADDQ(xPtr(x86_64.R10, 8), x86_64.RAX)
		p.ADDQ(xPtr(x86_64.R10, 24), x86_64.RAX)
		p.ADDQ(int64(32), x86_64.R10)
		p.CMPQ(x86_64.R11, x86_64.R10)
		p.JB(loop)
		p.MOVQ(x86_64.RAX, x86_64.RBX)
	} else {
		// Preserve the Go path's short-buffer writes and overlapping copy
		// behavior. Large strings also stay on Go's preemptible path.
		p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RSI)
		p.LEAQ(xSib(x86_64.R12, x86_64.R13, 1, 0), x86_64.RDI)
		p.MOVQ(x86_64.R10, x86_64.RDX)
		p.Link(loop)
		p.MOVQ(xPtr(x86_64.RDX, 8), x86_64.RCX)
		p.CMPQ(int64(4096), x86_64.RCX)
		p.JAE(slow)
		p.ADDQ(x86_64.RCX, x86_64.RAX)
		next := g.newLabel("smnext")
		p.CMPQ(x86_64.RDI, xPtr(x86_64.RDX, 0))
		p.JAE(next)
		p.ADDQ(xPtr(x86_64.RDX, 0), x86_64.RCX)
		p.CMPQ(x86_64.RSI, x86_64.RCX)
		p.JA(slow)
		p.Link(next)
		p.ADDQ(int64(16), x86_64.RDX)
		p.CMPQ(x86_64.R11, x86_64.RDX)
		p.JB(loop)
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
		write := g.newLabel("smwrite")
		p.Link(write)
		g.emitCheckedString(x86_64.R10, 0)
		p.ADDQ(int64(16), x86_64.R10)
		p.CMPQ(x86_64.R11, x86_64.R10)
		p.JB(write)
	}
	p.JMP(done)
	p.Link(slow)
	return done
}
