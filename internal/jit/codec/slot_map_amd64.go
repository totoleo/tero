//go:build linux && amd64 && gc && go1.26 && !go1.28 && !goexperiment.mapsplitgroup && !race && !asan && !msan && !appengine && !android && !purego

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
	"reflect"
	"unsafe"

	"github.com/cloudwego/frugal/internal/defs"
	"github.com/cloudwego/frugal/internal/jit/vm"
	x86_64 "github.com/cloudwego/frugal/internal/jit/x64"
)

// Compare the second live slot against known headers. Never dereference
// string, slice or struct pointers read from the map during the probe.
func probeSlot[K comparable, V any](k K, v V) bool {
	var first K
	m := make(map[K]V)
	m[first] = v
	m[k] = v
	h := *(**smallStringMap)(unsafe.Pointer(&m))
	if h.used != 2 || h.dirLen != 0 || h.group == nil || h.writing != 0 {
		return false
	}
	var slot struct {
		k K
		v V
	}
	s := unsafe.Add(unsafe.Pointer(h.group), 8+unsafe.Sizeof(slot))
	same := func(a, b unsafe.Pointer, n uintptr) bool {
		return bytes.Equal(unsafe.Slice((*byte)(a), n), unsafe.Slice((*byte)(b), n))
	}
	return same(s, unsafe.Pointer(&k), unsafe.Sizeof(k)) &&
		same(unsafe.Add(s, unsafe.Offsetof(slot.v)), unsafe.Pointer(&v), unsafe.Sizeof(v))
}

func probeValues[K comparable](k K) bool {
	type child struct{ X int64 }
	return probeSlot(k, int32(-12)) && probeSlot(k, int64(-29)) && probeSlot(k, 1.5) &&
		probeSlot(k, "string") && probeSlot(k, &child{1}) &&
		probeSlot(k, []*child{{2}}) && probeSlot(k, []string{"x"})
}

func probeSlotLayouts() bool {
	return probeValues("key") && probeValues(int64(17)) && probeValues(int32(19))
}

type slotMapPlan struct {
	stride, valueOff   int32
	keySize, valueSize int
	list               bool
	leaf               []encInstr
	payload            int32
}

// Select only exact layouts covered by the probe. Named enums have an
// int64 slot but a four-byte wire size. A zero size denotes a string.
func planSlotMap(md *mapDesc) (slotMapPlan, bool) {
	s := slotMapPlan{payload: -1}
	switch md.fast {
	case mapFastStrI64, mapFastStrI32, mapFastStrF64,
		mapFastI64Str, mapFastI64I64, mapFastI64I32, mapFastI64F64,
		mapFastI32Str, mapFastI32I64, mapFastI32I32, mapFastI32F64,
		mapFastStrPtr, mapFastI32Ptr, mapFastI64Ptr,
		mapFastStrListStr, mapFastI32ListStr, mapFastI64ListStr,
		mapFastStrListPtr, mapFastI32ListRef, mapFastI64ListPtr:
	default:
		return s, false
	}
	if md.vIsSet {
		return s, false
	}
	key, val := md.rt.Key(), md.rt.Elem()
	s.keySize, s.valueSize = md.kFixed, md.vFixed
	// The supported fields have four- or eight-byte alignment.
	align := uintptr(val.Align())
	s.valueOff = int32((key.Size() + align - 1) &^ (align - 1))
	s.stride = int32(uintptr(s.valueOff) + val.Size())
	if key.Align() == 8 || val.Align() == 8 {
		s.stride = (s.stride + 7) &^ 7
	}
	v := md.v
	if v.T == defs.T_list {
		s.list = true
		v = v.V
	}
	if v.T == defs.T_string || (s.valueSize > 0 && v.T != defs.T_pointer) {
		return s, true
	}
	if v.T != defs.T_pointer || v.V == nil || v.V.T != defs.T_struct ||
		reflect.PointerTo(v.V.S).Implements(reflect.TypeOf((*defs.DefaultInitializer)(nil)).Elem()) {
		return s, false
	}
	// Compiling a nested type can invoke its InitDefault. The ordinary
	// path would not even resolve that type for a missing or empty map.
	for i := 0; i < v.V.S.NumField(); i++ {
		f := v.V.S.Field(i).Type
		switch f.Kind() {
		case reflect.Bool, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Float64, reflect.String:
		case reflect.Slice:
			if f.Elem().Kind() != reflect.Uint8 {
				return s, false
			}
		default:
			return s, false
		}
	}
	ir, _, err := compileEncoderIR(v.V.S, md.opts)
	if err != nil || len(ir.flatLists) > 0 {
		return s, false
	}
	s.leaf = leafBodyX64(ir)
	if len(s.leaf) == 0 {
		return s, false
	}
	s.valueSize = ir.flatBase
	if len(ir.flatTerms) != 0 {
		if !fitsInt32(int64(ir.flatTerms[0].lenOff)) {
			return s, false
		}
		s.payload = int32(ir.flatTerms[0].lenOff) - 8
	}
	return s, true
}

// R10/R11 delimit the current slot range. XMM4 saves WP. XMM5/6
// save the outer range while scanning a list. XMM7 saves slot zero.
// The first pass changes no observable state, including on a miss.
func (g *encGenX64) emitSlotMap(md *mapDesc, measure bool) *x86_64.Label {
	s, ok := planSlotMap(md)
	if !ok {
		return nil
	}
	p := g.p
	slow, done := g.newLabel("slotslow"), g.newLabel("slotdone")
	p.MOVQ(x86_64.R8, x86_64.XMM4)
	g.emitPackedStart(measure, slow)
	p.MOVQ(x86_64.R10, x86_64.XMM7)
	p.IMULQ(int64(s.stride), x86_64.RCX, x86_64.R11)
	p.ADDQ(x86_64.R10, x86_64.R11)
	p.LEAQ(xPtr(x86_64.RBX, 6), x86_64.RAX)
	p.MOVQ(xPtr(x86_64.R15, vm.EncOffLoopBudget), x86_64.RDX)
	if !measure {
		p.LEAQ(xSib(x86_64.R12, x86_64.RBX, 1, 0), x86_64.RSI)
		p.LEAQ(xSib(x86_64.R12, x86_64.R13, 1, 0), x86_64.RDI)
	}
	s.loop(g, measure, slow)
	if measure {
		p.MOVQ(x86_64.RAX, x86_64.RBX)
		if s.list {
			p.MOVQ(x86_64.RDX, xPtr(x86_64.R15, vm.EncOffLoopBudget))
		}
	} else {
		p.CMPQ(x86_64.R13, x86_64.RAX)
		p.JA(slow)
		// Charge the same copy budget as the string/string path, in
		// addition to all list elements, reserving one for eListNext.
		p.SUBQ(x86_64.RBX, x86_64.RAX)
		p.ADDQ(int64(255), x86_64.RAX)
		p.SHRQ(int64(8), x86_64.RAX)
		p.SUBQ(x86_64.RAX, x86_64.RDX)
		p.JBE(slow)
		p.MOVQ(x86_64.RDX, xPtr(x86_64.R15, vm.EncOffLoopBudget))
		p.MOVQ(x86_64.XMM4, x86_64.R8)
		p.MOVQ(xPtr(x86_64.R8, 0), x86_64.RCX)
		p.MOVL(xPtr(x86_64.RCX, 0), x86_64.ECX)
		p.BSWAPL(x86_64.ECX)
		p.MOVW(int64(md.kTag)|int64(md.vTag)<<8, xSib(x86_64.R12, x86_64.RBX, 1, 0))
		p.MOVL(x86_64.ECX, xSib(x86_64.R12, x86_64.RBX, 1, 2))
		p.ADDQ(int64(6), x86_64.RBX)
		p.MOVQ(x86_64.XMM7, x86_64.R10)
		s.loop(g, false, nil)
	}
	p.MOVQ(x86_64.XMM4, x86_64.R8)
	p.JMP(done)
	p.Link(slow)
	p.MOVQ(x86_64.XMM4, x86_64.R8)
	return done
}

// A non-nil slow label selects the read-only pass. RAX accumulates
// the wire end, RDX the remaining iteration budget.
func (s *slotMapPlan) loop(g *encGenX64, measure bool, slow *x86_64.Label) {
	p := g.p
	loop := g.newLabel("slot")
	p.Link(loop)
	p.MOVQ(x86_64.R10, x86_64.R8)
	emitSlotPart(g, s.keySize, 0, nil, -1, measure, slow)
	if s.list {
		item, done := g.newLabel("slotitem"), g.newLabel("slotnext")
		p.MOVQ(xPtr(x86_64.R10, s.valueOff+8), x86_64.RCX)
		if slow != nil {
			p.ADDQ(int64(5), x86_64.RAX)
			p.SUBQ(x86_64.RCX, x86_64.RDX)
			p.JBE(slow)
		} else {
			tag := defs.T_string
			if s.leaf != nil {
				tag = defs.T_struct
			}
			p.MOVB(int64(tag), xSib(x86_64.R12, x86_64.RBX, 1, 0))
			p.MOVL(x86_64.ECX, x86_64.EAX)
			p.BSWAPL(x86_64.EAX)
			p.MOVL(x86_64.EAX, xSib(x86_64.R12, x86_64.RBX, 1, 1))
			p.ADDQ(int64(5), x86_64.RBX)
		}
		p.TESTQ(x86_64.RCX, x86_64.RCX)
		p.JZ(done)
		p.MOVQ(x86_64.R10, x86_64.XMM5)
		p.MOVQ(x86_64.R11, x86_64.XMM6)
		p.MOVQ(xPtr(x86_64.R10, s.valueOff), x86_64.R10)
		stride := int64(8)
		if s.leaf == nil {
			stride = 16
			p.SHLQ(int64(1), x86_64.RCX)
		}
		p.LEAQ(xSib(x86_64.R10, x86_64.RCX, 8, 0), x86_64.R11)
		p.Link(item)
		p.MOVQ(x86_64.R10, x86_64.R8)
		emitSlotPart(g, s.valueSize, 0, s.leaf, s.payload, measure, slow)
		p.ADDQ(stride, x86_64.R10)
		p.CMPQ(x86_64.R11, x86_64.R10)
		p.JB(item)
		p.MOVQ(x86_64.XMM5, x86_64.R10)
		p.MOVQ(x86_64.XMM6, x86_64.R11)
		p.Link(done)
	} else {
		emitSlotPart(g, s.valueSize, s.valueOff, s.leaf, s.payload, measure, slow)
	}
	p.ADDQ(int64(s.stride), x86_64.R10)
	p.CMPQ(x86_64.R11, x86_64.R10)
	p.JB(loop)
}

// Consume a scalar, string or pointed-to leaf at R8 + off. A leaf
// has only fixed fields and at most one checked payload.
func emitSlotPart(g *encGenX64, size int, off int32, leaf []encInstr, payload int32, measure bool, slow *x86_64.Label) {
	p := g.p
	if leaf != nil {
		p.MOVQ(xPtr(x86_64.R8, off), x86_64.R8)
	}
	if slow != nil {
		if leaf != nil {
			p.TESTQ(x86_64.R8, x86_64.R8)
			p.JZ(slow)
		}
		if size == 0 {
			size = 4
			payload = off
		}
		p.ADDQ(int64(size), x86_64.RAX)
		if payload < 0 {
			return
		}
		p.MOVQ(xPtr(x86_64.R8, payload+8), x86_64.RCX)
		p.ADDQ(x86_64.RCX, x86_64.RAX)
		if measure {
			return
		}
		p.CMPQ(int64(4096), x86_64.RCX)
		p.JAE(slow)
		next := g.newLabel("slotok")
		p.CMPQ(x86_64.RDI, xPtr(x86_64.R8, payload))
		p.JAE(next)
		p.ADDQ(xPtr(x86_64.R8, payload), x86_64.RCX)
		p.CMPQ(x86_64.RSI, x86_64.RCX)
		p.JA(slow)
		p.Link(next)
		return
	}
	switch {
	case leaf != nil:
		for _, in := range leaf {
			switch in.op {
			case eWriteFieldScalarAt, eSeek, eWriteHdr, eWriteByte:
				g.emitInstr(in)
			case eWriteStr:
				g.flushBuf()
				g.emitCheckedString(x86_64.R8, payload)
			}
		}
	case size == 0:
		g.emitCheckedString(x86_64.R8, off)
	default:
		g.wpOff = int64(off)
		g.emitInstr(encInstr{op: eWriteScalar, iv: int64(size)})
	}
	g.flushBuf()
	g.wpOff = 0
}
