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
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/cloudwego/frugal/internal/defs"
	"github.com/cloudwego/frugal/internal/jit/mem"
	"github.com/cloudwego/frugal/internal/jit/vm"
	"github.com/cloudwego/frugal/internal/opts"
	"github.com/cloudwego/gopkg/protocol/thrift"
)

var (
	EncMissCount uint64
	EncTypeCount uint64

	encCache = newEncProgCache()

	// A read-only entry for bounded, non-flat measurements on supported hosts.
	emitShortMeasure func(*encIR) []byte

	errNoMem      = errors.New("frugal: buffer is too small")
	errEncOver    = errors.New("frugal: encoder stack overflow")
	errDuplicated = errors.New("frugal: duplicated element within sets")
)

type encProg struct {
	leafPC      uintptr
	entryPC     uintptr
	vt          reflect.Type
	isPtr       bool
	elemProg    *encProg
	directIface bool
	flatMeasure bool
	flatBase    int
	flatTerms   []flatSizeTerm
	maps        []*mapDesc
	defers      []reflect.Type
	strLit      [][]byte // keep pinned while entryPC is live
	opts        opts.Options
	encSizeHint atomic.Uint32
	appendField appendField
	emptySizes  atomic.Pointer[appendSizes]
	flatLists   []payloadListTerm
	sizePC      uintptr
	appendPlan  *defs.AppendPlan
}

const maxAdaptiveEncHint = 1 << 20

func isDirectIface(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return true
	case reflect.Array:
		return t.Len() == 1 && isDirectIface(t.Elem())
	case reflect.Struct:
		return t.NumField() == 1 && isDirectIface(t.Field(0).Type)
	default:
		return false
	}
}

// Keep the old bound on simultaneous assemblies. All type resolution
// and user initializers have finished before the assembler takes this lock.
var assembleEncoder sync.Mutex

func loadEncoder(ir *encIR, vt reflect.Type, o opts.Options) (*encProg, error) {
	assembleEncoder.Lock()
	defer assembleEncoder.Unlock()
	code, err := emitEncoderNative(ir)
	if err != nil {
		return nil, err
	}
	mainSize := len(code)
	if runtime.GOARCH == "amd64" && vt.Kind() == reflect.Struct && len(ir.flatLists) == 0 {
		code = append(code, emitLeafEncoderAMD64(ir)...)
	}
	sizeStart := len(code)
	if emitShortMeasure != nil && !ir.flatMeasure && vt.Kind() == reflect.Struct {
		code = append(code, emitShortMeasure(ir)...)
	}
	pc, err := mem.Load(code)
	if err != nil {
		return nil, err
	}
	var leafPC, sizePC uintptr
	if sizeStart != mainSize {
		leafPC = pc + uintptr(mainSize)
	}
	if len(code) != sizeStart {
		sizePC = pc + uintptr(sizeStart)
	}
	atomic.AddUint64(&EncTypeCount, 1)
	return &encProg{
		appendField: ir.appendField,
		appendPlan:  defs.PlanAppend(vt),
		entryPC:     pc,
		leafPC:      leafPC,
		sizePC:      sizePC,
		vt:          vt,
		directIface: isDirectIface(vt),
		flatMeasure: ir.flatMeasure,
		flatBase:    ir.flatBase,
		flatTerms:   ir.flatTerms,
		flatLists:   ir.flatLists,
		maps:        ir.maps,
		defers:      ir.defers,
		strLit:      ir.strLit,
		opts:        o,
	}, nil
}

func resolveEncoder(key uintptr, vt reflect.Type, o opts.Options) (*encProg, error) {
	if p, ok := encCache.get(key); ok {
		return p, nil
	}
	if vt.Kind() == reflect.Pointer {
		ep, err := resolveEncoder(rtypeKey(vt.Elem()), vt.Elem(), o)
		if err != nil {
			return nil, err
		}
		return encCache.getOrCompute(key, func() (*encProg, error) {
			return &encProg{
				vt:          vt,
				isPtr:       true,
				elemProg:    ep,
				directIface: true,
				opts:        o,
			}, nil
		})
	}
	atomic.AddUint64(&EncMissCount, 1)
	p, err := encCache.getOrCompute(key, func() (*encProg, error) {
		ir, _, err := compileEncoderIR(vt, o)
		if err != nil {
			return nil, err
		}
		return loadEncoder(ir, vt, o)
	})
	return p, err
}

// PretouchEncoder compiles vt ahead of time and returns deferred child types.
func PretouchEncoder(vt reflect.Type, o opts.Options) (map[reflect.Type]struct{}, error) {
	key := rtypeKey(vt)
	if _, ok := encCache.get(key); ok {
		return nil, nil
	}
	var defers map[reflect.Type]struct{}
	_, err := encCache.getOrCompute(key, func() (*encProg, error) {
		ir, d, err := compileEncoderIR(vt, o)
		if err != nil {
			return nil, err
		}
		defers = d
		return loadEncoder(ir, vt, o)
	})
	return defers, err
}

// jitPtr converts a valid Go heap/slice pointer returned as a uintptr from
// the Leaf-Frame JIT register context back into unsafe.Pointer without
// tripping -d=checkptr=2 provenance tracking across the asm boundary.
//
//go:nocheckptr
//go:noinline
func jitPtr(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

// stringPayloadSize includes the length prefixes of all elements. Group
// additions within this call only. Callers may replace any string before
// the next measurement or write.
func stringPayloadSize(values []string) int {
	size := 4 * len(values)
	for len(values) >= 4 {
		size += (len(values[0]) + len(values[1])) + (len(values[2]) + len(values[3]))
		values = values[4:]
	}
	for i := range values {
		size += len(values[i])
	}
	return size
}

// The fixed list headers are in flatBase. Only the four-byte element
// lengths and their payload sizes remain. Read current lengths on every
// call, including when an earlier call measured a different slice.
func (prog *encProg) payloadSize(data unsafe.Pointer) int {
	size := 0
	for _, t := range prog.flatLists {
		p := unsafe.Add(data, t.off)
		if t.binary {
			values := *(*[][]byte)(p)
			size += 4 * len(values)
			for i := range values {
				size += len(values[i])
			}
		} else {
			size += stringPayloadSize(*(*[]string)(p))
		}
	}
	return size
}

// EncodedSize measures the Thrift Binary encoded size of val.
func EncodedSize(val interface{}) int {
	typKey, data := efaceParts(val)
	if typKey != 0 {
		if prog, ok := encCache.getFast(typKey); ok {
			if prog.isPtr {
				if data == nil {
					return 0
				}
				prog = prog.elemProg
			} else if prog.directIface {
				goto slow
			}
			if prog.flatMeasure {
				sz := prog.flatBase
				terms := prog.flatTerms
				switch len(terms) {
				case 0:
				case 1:
					sz += int(*(*int64)(unsafe.Add(data, terms[0].lenOff))) * terms[0].mult
				case 2:
					sz += int(*(*int64)(unsafe.Add(data, terms[0].lenOff))) * terms[0].mult
					sz += int(*(*int64)(unsafe.Add(data, terms[1].lenOff))) * terms[1].mult
				case 3:
					sz += int(*(*int64)(unsafe.Add(data, terms[0].lenOff))) * terms[0].mult
					sz += int(*(*int64)(unsafe.Add(data, terms[1].lenOff))) * terms[1].mult
					sz += int(*(*int64)(unsafe.Add(data, terms[2].lenOff))) * terms[2].mult
				case 4:
					sz += int(*(*int64)(unsafe.Add(data, terms[0].lenOff))) * terms[0].mult
					sz += int(*(*int64)(unsafe.Add(data, terms[1].lenOff))) * terms[1].mult
					sz += int(*(*int64)(unsafe.Add(data, terms[2].lenOff))) * terms[2].mult
					sz += int(*(*int64)(unsafe.Add(data, terms[3].lenOff))) * terms[3].mult
				default:
					for _, t := range terms {
						sz += int(*(*int64)(unsafe.Add(data, t.lenOff))) * t.mult
					}
				}
				if len(prog.flatLists) > 0 {
					sz += prog.payloadSize(data)
				}
				runtime.KeepAlive(val)
				return sz
			}
			if pc := prog.sizePC; pc != 0 {
				n := vm.Enter(pc, data)
				runtime.KeepAlive(val)
				if n >= 0 {
					return n
				}
			}
		}
	}
slow:
	n, err := EncodeObject(nil, nil, val)
	if err != nil {
		panic(fmt.Errorf("frugal: cannot measure encoded size: %w", err))
	}
	return n
}

// The VM holds WP as an integer, so stack relocation cannot fix it.
// Returning the address across a non-inlined call makes the slot escape.
//
//go:noinline
func newDirectWord(p unsafe.Pointer) *unsafe.Pointer { return &p }

// EncodeObject encodes val into buf (or measures size when buf == nil).
func EncodeObject(buf []byte, w thrift.NocopyWriter, val interface{}) (int, error) {
	typKey, data := efaceParts(val)
	if typKey == 0 {
		return 0, errors.New("frugal: cannot encode nil interface")
	}
	prog, ok := encCache.getFast(typKey)
	if !ok {
		if prog, ok = encCache.get(typKey); !ok {
			var err error
			prog, err = resolveEncoder(typKey, reflect.TypeOf(val), opts.GetDefaultOptions())
			if err != nil {
				return -1, err
			}
		}
	}

	if prog.isPtr {
		if data == nil {
			return 0, nil
		}
		prog = prog.elemProg
	} else if prog.directIface {
		// The VM holds an integer address across exits. Use a stable
		// heap slot even when an initializer or writer grows the stack.
		data = unsafe.Pointer(newDirectWord(data))
	}

	if prog.appendPlan != nil && len(buf) != 0 && prog.appendPlan.Overlaps(buf, data) {
		data = prog.appendPlan.Snapshot(buf, data, w != nil)
	}

	if prog.leafPC != 0 && len(buf) >= prog.flatBase && !prog.directIface {
		if len(prog.flatTerms) == 0 {
			return prog.writeScalars(buf, data), nil
		}
		if w == nil {
			if n := prog.writePayload(buf, data); n != 0 {
				return n, nil
			}
		}
	}

	n, err := runEncode(prog, buf, w, uintptr(data))
	// Keep both the original input and any slot or private view alive.
	runtime.KeepAlive(data)
	runtime.KeepAlive(val)
	runtime.KeepAlive(buf)
	return n, err
}

func roundEncHint(n int) uint32 {
	if n <= 0 {
		return 64
	}
	if n <= 2048 {
		return uint32(n)
	}
	pad := n >> 5
	if pad > 4096 {
		pad = 4096
	}
	h := (n + pad + 63) &^ 63
	if h > maxAdaptiveEncHint {
		h = maxAdaptiveEncHint
	}
	return uint32(h)
}

func growSlice(dst []byte, need int) []byte {
	base := len(dst)
	newCap := base + need
	if base > 0 {
		if double := cap(dst) * 2; double > newCap {
			newCap = double
		}
	}
	next := make([]byte, base, newCap)
	if base > 0 {
		copy(next, dst)
	}
	return next
}

// AppendObject appends the Thrift Binary Protocol serialization of val to dst
// and returns the extended slice, preserving dst[:len(dst)].
func AppendObject(dst []byte, val interface{}) ([]byte, error) {
	typKey, data := efaceParts(val)
	if typKey == 0 {
		return dst, errors.New("frugal: cannot encode nil interface")
	}
	prog, ok := encCache.getFast(typKey)
	if !ok {
		if prog, ok = encCache.get(typKey); !ok {
			var err error
			prog, err = resolveEncoder(typKey, reflect.TypeOf(val), opts.GetDefaultOptions())
			if err != nil {
				return dst, err
			}
		}
	}

	var wp uintptr
	var dataPtr unsafe.Pointer
	var directSlot *unsafe.Pointer
	if prog.isPtr {
		if data == nil {
			// Nil top-level pointer encodes 0 bytes (matches EncodeObject).
			return dst, nil
		}
		dataPtr = data
		wp = uintptr(data)
		prog = prog.elemProg
	} else if prog.directIface {
		directSlot = newDirectWord(data)
		dataPtr = unsafe.Pointer(directSlot)
		wp = uintptr(dataPtr)
	} else {
		dataPtr = data
		wp = uintptr(data)
	}

	base := len(dst)
	avail := cap(dst) - base
	hintSlot := &prog.encSizeHint
	hint := int(hintSlot.Load())
	grow := avail == 0 || (base > 0 && hint > 0 && avail < hint)
	// A new allocation is disjoint from every live source. Check an
	// existing tail before a header can overwrite bytes needed later.
	if !grow && prog.appendPlan != nil {
		dst = prog.appendPlan.Separate(dst, dataPtr)
		grow = cap(dst) == base
	}
	if grow {
		// Select the empty-buffer size class only for the original
		// zero-capacity case, keeping reusable buffer hints independent.
		if base == 0 && avail == 0 && prog.appendField.index != 0 {
			hintSlot = prog.emptyHint(val)
			hint = int(hintSlot.Load())
		}
		need := hint
		if need == 0 {
			if prog.flatMeasure {
				sz := prog.flatBase
				for _, t := range prog.flatTerms {
					sz += int(*(*int64)(unsafe.Add(dataPtr, t.lenOff))) * t.mult
				}
				if len(prog.flatLists) > 0 {
					sz += prog.payloadSize(dataPtr)
				}
				need = sz
				if sz > 0 && sz <= maxAdaptiveEncHint {
					h := roundEncHint(sz)
					hintSlot.Store(h)
					hint = int(h)
				}
			} else {
				need = 256
			}
		}
		if need <= 0 {
			need = 64
		}
		if base == 0 {
			dst = make([]byte, 0, need)
		} else {
			dst = growSlice(dst, need)
		}
	}

	out := dst[base:cap(dst)]
	n, err := runEncode(prog, out, nil, wp)
	if err == nil {
		if n <= maxAdaptiveEncHint && (n > hint || (hint > 0 && n < hint>>1)) {
			hintSlot.Store(roundEncHint(n))
		}
		runtime.KeepAlive(val)
		runtime.KeepAlive(directSlot)
		return dst[:base+n], nil
	}

	if errors.Is(err, errNoMem) {
		exact, merr := runEncode(prog, nil, nil, wp)
		if merr != nil {
			runtime.KeepAlive(val)
			runtime.KeepAlive(directSlot)
			return dst[:base], merr
		}
		if exact <= maxAdaptiveEncHint && (exact > hint || (hint > 0 && exact < hint>>1)) {
			hintSlot.Store(roundEncHint(exact))
		}
		if base == 0 {
			dst = make([]byte, 0, exact)
		} else {
			next := make([]byte, base, base+exact)
			copy(next, dst)
			dst = next
		}
		n, err = runEncode(prog, dst[base:base+exact], nil, wp)
		runtime.KeepAlive(val)
		runtime.KeepAlive(directSlot)
		if err != nil {
			return dst[:base], err
		}
		return dst[:base+n], nil
	}

	runtime.KeepAlive(val)
	runtime.KeepAlive(directSlot)
	return dst[:base], err
}

func runEncode(prog *encProg, buf []byte, w thrift.NocopyWriter, wp uintptr) (int, error) {
	var ctx vm.EncodeCtx
	var pair stringMapPair
	if len(buf) > 0 {
		ctx.BufPtr = unsafe.Pointer(unsafe.SliceData(buf))
		ctx.BufLen = int64(len(buf))
	} else if buf != nil {
		// Non-nil empty slice: still enter encode mode so ErrNoMem is returned if needed.
		ctx.BufPtr = unsafe.Pointer(&zeroByte)
		ctx.BufLen = 0
	}
	ctx.WP = wp
	// StackPtr == 0 tells JIT to derive InlineStack directly from CTX (stack-move safe!).
	ctx.StackCap = vm.EncInlineStackCap
	ctx.LoopBudget = vm.DefaultLoopBudget
	if w != nil {
		ctx.HasNoCopy = 1
	}

	var dynStack []vm.EncFrame
	pc := prog.entryPC

	for {
		exit := vm.Enter(pc, unsafe.Pointer(&ctx))
		switch exit {
		case vm.ExitDone:
			return int(ctx.Pos), nil
		case vm.ExitError:
			switch ctx.ErrCode {
			case vm.ErrNoMem:
				return int(ctx.Pos), errNoMem
			case vm.ErrStackOverflow:
				return int(ctx.Pos), errEncOver
			case vm.ErrDuplicatedSet:
				return int(ctx.Pos), errDuplicated
			default:
				return int(ctx.Pos), fmt.Errorf("frugal: encoder error %d", ctx.ErrCode)
			}
		case vm.ExitYield:
			ctx.LoopBudget = vm.DefaultLoopBudget
			pc = prog.entryPC + uintptr(ctx.ResumeOff)
		case vm.ExitGrowStack:
			newCap := int(ctx.StackCap) * 2
			if newCap > defs.StackSize {
				if int(ctx.StackCap) >= defs.StackSize {
					return int(ctx.Pos), errEncOver
				}
				newCap = defs.StackSize
			}
			ns := make([]vm.EncFrame, newCap)
			if dynStack == nil {
				copy(ns, ctx.InlineStack[:ctx.ST])
			} else {
				copy(ns, dynStack[:ctx.ST])
			}
			dynStack = ns
			ctx.StackPtr = uintptr(unsafe.Pointer(&dynStack[0]))
			ctx.StackCap = int64(len(dynStack))
			pc = prog.entryPC + uintptr(ctx.ResumeOff)
		case vm.ExitCheckUnique:
			if checkUnique(ctx.Arg0, ctx.Arg2, ctx.Arg1) {
				return int(ctx.Pos), errDuplicated
			}
			pc = prog.entryPC + uintptr(ctx.ResumeOff)
		case vm.ExitWriteNoCopy:
			n := int(ctx.Arg1)
			src := unsafe.Slice((*byte)(jitPtr(ctx.Arg2)), n)
			if err := w.WriteDirect(src, int(ctx.BufLen)-int(ctx.Pos)-n); err != nil {
				return int(ctx.Pos), err
			}
			ctx.Pos += int64(n)
			pc = prog.entryPC + uintptr(ctx.ResumeOff)
		case vm.ExitMapList:
			md := prog.maps[ctx.Arg0]
			maps := *(*[]unsafe.Pointer)(jitPtr(ctx.WP))
			var n int
			var err error
			if ctx.BufPtr == nil {
				n, err = measureMapList(md, maps, &pair)
			} else {
				n, err = encodeMapList(md, buf[ctx.Pos:], w, maps, &pair)
			}
			ctx.Pos += int64(n)
			if err != nil {
				return int(ctx.Pos), err
			}
			pc = prog.entryPC + uintptr(ctx.ResumeOff)
		case vm.ExitMeasureMap:
			md := prog.maps[ctx.Arg0]
			sz, err := measureMapWithPair(md, *(*unsafe.Pointer)(jitPtr(ctx.WP)), &pair)
			if err != nil {
				return int(ctx.Pos), err
			}
			ctx.Pos += int64(sz)
			pc = prog.entryPC + uintptr(ctx.ResumeOff)
		case vm.ExitEncodeMap:
			md := prog.maps[ctx.Arg0]
			written, err := encodeMapWithPair(md, buf[ctx.Pos:], w, *(*unsafe.Pointer)(jitPtr(ctx.WP)), &pair)
			if err != nil {
				return int(ctx.Pos), err
			}
			ctx.Pos += int64(written)
			pc = prog.entryPC + uintptr(ctx.ResumeOff)
		case vm.ExitEncodeDefer:
			dt := prog.defers[ctx.Arg0]
			child, err := resolveEncoder(rtypeKey(dt), dt, prog.opts)
			if err != nil {
				return int(ctx.Pos), err
			}
			var subBuf []byte
			if ctx.BufPtr != nil {
				subBuf = buf[ctx.Pos:]
			}
			n, err := runEncode(child, subBuf, w, ctx.WP)
			if err != nil {
				return int(ctx.Pos), err
			}
			ctx.Pos += int64(n)
			pc = prog.entryPC + uintptr(ctx.ResumeOff)
		default:
			panic(fmt.Sprintf("frugal: unknown encoder VM exit %d", exit))
		}
	}
}

var zeroByte byte

// --- SwissMap-Native Map Measure & Encode (zero go:linkname) ---

// A map occupies one GC-scanned word. Report only complete elements
// on failure, matching the per-element VM exit's cursor.
func measureMapList(md *mapDesc, maps []unsafe.Pointer, pair *stringMapPair) (int, error) {
	size := 0
	for _, m := range maps {
		n, err := measureMapWithPair(md, m, pair)
		if err != nil {
			return size, err
		}
		size += n
	}
	return size, nil
}

func encodeMapList(md *mapDesc, buf []byte, w thrift.NocopyWriter, maps []unsafe.Pointer, pair *stringMapPair) (int, error) {
	pos := 0
	for _, m := range maps {
		n, err := encodeMapWithPair(md, buf[pos:], w, m, pair)
		if err != nil {
			return pos, err
		}
		pos += n
	}
	return pos, nil
}

type shortMapKeys struct{ first, second string }

// One runEncode invocation can span many sibling lists. Keep only its two
// most recent short key sets, never map values. Measuring and writing start
// with independent state. next[i] predicts which set will follow set i.
type stringMapPair struct {
	keys                     [2]shortMapKeys
	next                     [2]uint8
	last, used, misses, skip uint8
}

// An observed key set predicts the next set. The prediction is only a
// lookup order. Two distinct hits and len(m) == 2 prove full coverage.
func (p *stringMapPair) lookup(m map[string]string) (keys *shortMapKeys, x, y string) {
	if p.skip != 0 {
		p.skip--
		return nil, "", ""
	}
	slot := uint8(0)
	if p.used != 0 {
		slot = p.next[p.last]
		keys = &p.keys[slot]
		if left, ok := m[keys.first]; ok {
			if right, ok := m[keys.second]; ok {
				p.last = slot
				p.misses = 0
				return keys, left, right
			}
		}
		if p.used == 2 {
			slot ^= 1
			keys = &p.keys[slot]
			if left, ok := m[keys.first]; ok {
				if right, ok := m[keys.second]; ok {
					p.next[p.last] = slot
					p.last = slot
					p.misses = 0
					return keys, left, right
				}
			}
		}
		p.misses++
		if p.misses >= 2 {
			// Avoid repeated failed lookups when the key set keeps changing.
			p.skip = 16
			p.used, p.misses = 0, 0
			return nil, "", ""
		}
		// Keep the previous set so an isolated outlier is cheap.
		slot = p.last ^ 1
	}
	keys = &p.keys[slot]
	first := true
	for k, v := range m {
		if first {
			keys.first, x, first = k, v, false
		} else {
			keys.second, y = k, v
			break
		}
	}
	// Long keys are valid for this entry but never eligible for lookup.
	if len(keys.first) > 32 || len(keys.second) > 32 {
		p.used, p.misses = 0, 0
	} else {
		if p.used < 2 {
			p.used++
		}
		p.next[p.last] = slot
		p.next[slot] = slot
		p.last = slot
	}
	return keys, x, y
}

func writeStringEntry(buf []byte, pos int, k, v string) (int, error) {
	if 8+len(k)+len(v) > len(buf)-pos {
		return pos, errNoMem
	}
	binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
	pos += 4
	pos += copy(buf[pos:], k)
	binary.BigEndian.PutUint32(buf[pos:], uint32(len(v)))
	pos += 4
	return pos + copy(buf[pos:], v), nil
}

// Fixed frames only need two pointers and no dynamic length check.
func (prog *encProg) writeScalars(buf []byte, p unsafe.Pointer) int {
	args := [2]unsafe.Pointer{unsafe.Pointer(unsafe.SliceData(buf)), p}
	vm.Enter(prog.leafPC, unsafe.Pointer(&args))
	return prog.flatBase
}

// Caller checks flatBase. Return zero to retry the VM when the payload
// exceeds the remaining space. A complete frame always includes STOP.
func (prog *encProg) writePayload(buf []byte, p unsafe.Pointer) int {
	size := *(*int)(unsafe.Add(p, prog.flatTerms[0].lenOff))
	if uint(size) > uint(len(buf)-prog.flatBase) {
		return 0
	}
	args := struct {
		out, src unsafe.Pointer
		size     int
	}{unsafe.Pointer(unsafe.SliceData(buf)), p, size}
	vm.Enter(prog.leafPC, unsafe.Pointer(&args))
	return prog.flatBase + size
}

func encodeMapStruct(prog *encProg, buf []byte, w thrift.NocopyWriter, p unsafe.Pointer) (int, error) {
	if prog.leafPC != 0 && len(buf) >= prog.flatBase {
		if len(prog.flatTerms) == 0 {
			return prog.writeScalars(buf, p), nil
		}
		if w == nil {
			if n := prog.writePayload(buf, p); n != 0 {
				return n, nil
			}
		}
	}
	return runEncode(prog, buf, w, uintptr(p))
}

// measureMapStruct receives a non-nil pointer to a map key, value, or
// sequence element. Flat child programs can be measured without entering
// the VM. The caller handles nil struct pointers as a single STOP byte.
func measureMapStruct(prog *encProg, p unsafe.Pointer) (int, error) {
	if !prog.flatMeasure {
		return runEncode(prog, nil, nil, uintptr(p))
	}
	sz := prog.flatBase
	// Leaf encoders accept only fixed fields and at most one payload.
	if prog.leafPC != 0 {
		if len(prog.flatTerms) != 0 {
			sz += *(*int)(unsafe.Add(p, prog.flatTerms[0].lenOff))
		}
		return sz, nil
	}
	for _, term := range prog.flatTerms {
		sz += int(*(*int64)(unsafe.Add(p, term.lenOff))) * term.mult
	}
	if len(prog.flatLists) > 0 {
		sz += prog.payloadSize(p)
	}
	return sz, nil
}

func measureMapWithPair(md *mapDesc, rawMap unsafe.Pointer, pair *stringMapPair) (int, error) {
	mapPtr := unsafe.Pointer(&rawMap)
	// Fast monomorphic paths (zero reflection, native SwissMap).
	switch md.fast {
	case mapFastStrStr:
		m := *(*map[string]string)(mapPtr)
		if md.inList && pair != nil && len(m) == 2 {
			if keys, x, y := pair.lookup(m); keys != nil {
				return 6 + 4*4 + len(keys.first) + len(x) + len(keys.second) + len(y), nil
			}
		}
		sz := 6
		left := len(m)
		for k, v := range m {
			sz += 4 + len(k) + 4 + len(v)
			left--
			if left == 0 {
				break
			}
		}
		return sz, nil
	case mapFastStrI64:
		m := *(*map[string]int64)(mapPtr)
		vSize := 8
		if md.vIsEnum {
			vSize = 4
		}
		sz := 6 + len(m)*vSize
		for k := range m {
			sz += 4 + len(k)
		}
		return sz, nil
	case mapFastStrI32:
		m := *(*map[string]int32)(mapPtr)
		sz := 6 + len(m)*4
		for k := range m {
			sz += 4 + len(k)
		}
		return sz, nil
	case mapFastStrBool:
		m := *(*map[string]bool)(mapPtr)
		sz := 6 + len(m)
		for k := range m {
			sz += 4 + len(k)
		}
		return sz, nil
	case mapFastStrF64:
		m := *(*map[string]float64)(mapPtr)
		sz := 6 + len(m)*8
		for k := range m {
			sz += 4 + len(k)
		}
		return sz, nil
	case mapFastStrBin:
		m := *(*map[string][]byte)(mapPtr)
		sz := 6
		for k, v := range m {
			sz += 4 + len(k) + 4 + len(v)
		}
		return sz, nil
	case mapFastI64Str:
		m := *(*map[int64]string)(mapPtr)
		kSize := 8
		if md.kIsEnum {
			kSize = 4
		}
		sz := 6 + len(m)*kSize
		for _, v := range m {
			sz += 4 + len(v)
		}
		return sz, nil
	case mapFastI64I64:
		m := *(*map[int64]int64)(mapPtr)
		pairSize := 16
		if md.kIsEnum {
			pairSize -= 4
		}
		if md.vIsEnum {
			pairSize -= 4
		}
		return 6 + len(m)*pairSize, nil
	case mapFastI64I32:
		m := *(*map[int64]int32)(mapPtr)
		pairSize := 12
		if md.kIsEnum {
			pairSize = 8
		}
		return 6 + len(m)*pairSize, nil
	case mapFastI64I16:
		m := *(*map[int64]int16)(mapPtr)
		pairSize := 10
		if md.kIsEnum {
			pairSize = 6
		}
		return 6 + len(m)*pairSize, nil
	case mapFastI32Str:
		m := *(*map[int32]string)(mapPtr)
		sz := 6 + len(m)*4
		for _, v := range m {
			sz += 4 + len(v)
		}
		return sz, nil
	case mapFastI16I16:
		m := *(*map[int16]int16)(mapPtr)
		return 6 + len(m)*4, nil
	case mapFastI32I32:
		m := *(*map[int32]int32)(mapPtr)
		return 6 + len(m)*8, nil
	case mapFastI32I64:
		m := *(*map[int32]int64)(mapPtr)
		pairSize := 12
		if md.vIsEnum {
			pairSize = 8
		}
		return 6 + len(m)*pairSize, nil
	case mapFastI16Str:
		m := *(*map[int16]string)(mapPtr)
		sz := 6 + len(m)*2
		for _, v := range m {
			sz += 4 + len(v)
		}
		return sz, nil
	case mapFastI8Str:
		m := *(*map[int8]string)(mapPtr)
		sz := 6 + len(m)
		for _, v := range m {
			sz += 4 + len(v)
		}
		return sz, nil
	case mapFastStrListStr:
		m := *(*map[string][]string)(mapPtr)
		sz := 6 + len(m)*9
		for k, v := range m {
			sz += len(k)
			sz += stringPayloadSize(v)
		}
		return sz, nil
	case mapFastI64ListStr:
		m := *(*map[int64][]string)(mapPtr)
		sz := 6 + len(m)*13
		for _, v := range m {
			sz += stringPayloadSize(v)
		}
		return sz, nil
	case mapFastI32ListStr:
		m := *(*map[int32][]string)(mapPtr)
		sz := 6 + len(m)*9
		for _, v := range m {
			sz += stringPayloadSize(v)
		}
		return sz, nil
	case mapFastStrListI64:
		m := *(*map[string][]int64)(mapPtr)
		sz := 6 + len(m)*9
		for k, v := range m {
			sz += len(k) + len(v)*8
		}
		return sz, nil
	case mapFastStrListI32:
		m := *(*map[string][]int32)(mapPtr)
		sz := 6 + len(m)*9
		for k, v := range m {
			sz += len(k) + len(v)*4
		}
		return sz, nil
	case mapFastI64ListI64:
		m := *(*map[int64][]int64)(mapPtr)
		sz := 6 + len(m)*13
		for _, v := range m {
			sz += len(v) * 8
		}
		return sz, nil
	case mapFastI64ListI32:
		m := *(*map[int64][]int32)(mapPtr)
		sz := 6 + len(m)*13
		for _, v := range m {
			sz += len(v) * 4
		}
		return sz, nil
	case mapFastI64Bool:
		m := *(*map[int64]bool)(mapPtr)
		return 6 + len(m)*9, nil
	case mapFastI64F64:
		m := *(*map[int64]float64)(mapPtr)
		return 6 + len(m)*16, nil
	case mapFastI32Bool:
		m := *(*map[int32]bool)(mapPtr)
		return 6 + len(m)*5, nil
	case mapFastI32F64:
		m := *(*map[int32]float64)(mapPtr)
		return 6 + len(m)*12, nil
	case mapFastI64Bin:
		m := *(*map[int64][]byte)(mapPtr)
		sz := 6 + len(m)*12
		for _, v := range m {
			sz += len(v)
		}
		return sz, nil
	case mapFastI32Bin:
		m := *(*map[int32][]byte)(mapPtr)
		sz := 6 + len(m)*8
		for _, v := range m {
			sz += len(v)
		}
		return sz, nil
	case mapFastI64Ptr:
		m := *(*map[int64]unsafe.Pointer)(mapPtr)
		if len(m) == 0 {
			return 6, nil
		}
		kSize := 8
		if md.kIsEnum {
			kSize = 4
		}
		sz := 6 + len(m)*kSize
		if md.v.T == defs.T_map {
			for _, v := range m {
				n, err := measureMapWithPair(md.vMapDesc, v, pair)
				if err != nil {
					return sz, err
				}
				sz += n
			}
			return sz, nil
		}
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return sz, err
		}
		for _, v := range m {
			if v == nil {
				sz++
				continue
			}
			n, err := measureMapStruct(vProg, v)
			if err != nil {
				return sz, err
			}
			sz += n
		}
		return sz, nil
	case mapFastI32Ptr:
		m := *(*map[int32]unsafe.Pointer)(mapPtr)
		if len(m) == 0 {
			return 6, nil
		}
		sz := 6 + len(m)*4
		if md.v.T == defs.T_map {
			for _, v := range m {
				n, err := measureMapWithPair(md.vMapDesc, v, pair)
				if err != nil {
					return sz, err
				}
				sz += n
			}
			return sz, nil
		}
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return sz, err
		}
		for _, v := range m {
			if v == nil {
				sz++
				continue
			}
			n, err := measureMapStruct(vProg, v)
			if err != nil {
				return sz, err
			}
			sz += n
		}
		return sz, nil
	case mapFastStrPtr:
		m := *(*map[string]unsafe.Pointer)(mapPtr)
		if len(m) == 0 {
			return 6, nil
		}
		sz := 6
		if md.v.T == defs.T_map {
			for k, v := range m {
				n, err := measureMapWithPair(md.vMapDesc, v, pair)
				if err != nil {
					return sz, err
				}
				sz += 4 + len(k) + n
			}
			return sz, nil
		}
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return sz, err
		}
		for k, v := range m {
			sz += 4 + len(k)
			if v == nil {
				sz++
				continue
			}
			n, err := measureMapStruct(vProg, v)
			if err != nil {
				return sz, err
			}
			sz += n
		}
		return sz, nil
	case mapFastI32ListRef:
		m := *(*map[int32][]unsafe.Pointer)(mapPtr)
		size := 6 + 9*len(m)
		var child *encProg
		for _, row := range m {
			if md.vMapDesc != nil {
				n, err := measureMapList(md.vMapDesc, row, pair)
				if err != nil {
					return size, err
				}
				size += n
				continue
			}
			for _, el := range row {
				if el == nil {
					size++
					continue
				}
				if child == nil {
					var err error
					if child, err = md.resolveEncProg(false); err != nil {
						return size, err
					}
				}
				n, err := measureMapStruct(child, el)
				if err != nil {
					return size, err
				}
				size += n
			}
		}
		return size, nil
	case mapFastI64ListPtr:
		m := *(*map[int64][]unsafe.Pointer)(mapPtr)
		if len(m) == 0 {
			return 6, nil
		}
		kSize := 8
		if md.kIsEnum {
			kSize = 4
		}
		sz := 6 + len(m)*(kSize+5)
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return sz, err
		}
		for _, list := range m {
			for _, ep := range list {
				if ep == nil {
					sz++
					continue
				}
				n, err := measureMapStruct(vProg, ep)
				if err != nil {
					return sz, err
				}
				sz += n
			}
		}
		return sz, nil
	case mapFastStrListPtr:
		m := *(*map[string][]unsafe.Pointer)(mapPtr)
		if len(m) == 0 {
			return 6, nil
		}
		sz := 6
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return sz, err
		}
		for k, list := range m {
			sz += 4 + len(k) + 5
			for _, ep := range list {
				if ep == nil {
					sz++
					continue
				}
				n, err := measureMapStruct(vProg, ep)
				if err != nil {
					return sz, err
				}
				sz += n
			}
		}
		return sz, nil
	case mapFastPtrPtr:
		m := *(*map[unsafe.Pointer]unsafe.Pointer)(mapPtr)
		if len(m) == 0 {
			return 6, nil
		}
		sz := 6
		kProg, err := md.resolveEncProg(true)
		if err != nil {
			return sz, err
		}
		if md.v.T == defs.T_map {
			for k, v := range m {
				if k == nil {
					sz++
				} else {
					kn, err := measureMapStruct(kProg, k)
					if err != nil {
						return sz, err
					}
					sz += kn
				}
				vn, err := measureMapWithPair(md.vMapDesc, v, pair)
				if err != nil {
					return sz, err
				}
				sz += vn
			}
			return sz, nil
		}
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return sz, err
		}
		for k, v := range m {
			if k == nil {
				sz++
			} else {
				kn, err := measureMapStruct(kProg, k)
				if err != nil {
					return sz, err
				}
				sz += kn
			}
			if v == nil {
				sz++
			} else {
				vn, err := measureMapStruct(vProg, v)
				if err != nil {
					return sz, err
				}
				sz += vn
			}
		}
		return sz, nil
	}

	// General SwissMap-safe path via standard reflect.MapIter (zero reflect.NewAt / ptrTo, zero defer).
	if rawMap == nil {
		return 6, nil
	}
	sc := md.getScratch()
	*(*unsafe.Pointer)(sc.mp) = rawMap
	cnt := sc.mv.Len()
	if cnt == 0 {
		md.putScratch(sc)
		return 6, nil
	}
	if md.kFixed > 0 && md.vFixed > 0 {
		md.putScratch(sc)
		return 6 + cnt*(md.kFixed+md.vFixed), nil
	}
	sz := 6
	if md.kFixed > 0 {
		sz += cnt * md.kFixed
	}
	if md.vFixed > 0 {
		sz += cnt * md.vFixed
	}

	var kProg, vProg *encProg
	var err error
	if md.kFixed == 0 && (md.k.T == defs.T_struct || (md.k.T == defs.T_pointer && md.k.V.T == defs.T_struct)) {
		if kProg, err = md.resolveEncProg(true); err != nil {
			md.putScratch(sc)
			return sz, err
		}
	}
	if md.vFixed == 0 && (md.v.T == defs.T_struct || (md.v.T == defs.T_pointer && md.v.V.T == defs.T_struct)) {
		if vProg, err = md.resolveEncProg(false); err != nil {
			md.putScratch(sc)
			return sz, err
		}
	}

	sc.iter.Reset(sc.mv)
	for sc.iter.Next() {
		if md.kFixed == 0 {
			sc.kv.SetIterKey(&sc.iter)
			n, err := measureElem(md.k, md.kMapDesc, kProg, sc.kp, md.opts, pair)
			if err != nil {
				md.putScratch(sc)
				return sz, err
			}
			sz += n
		}
		if md.vFixed == 0 {
			sc.vv.SetIterValue(&sc.iter)
			n, err := measureElem(md.v, md.vMapDesc, vProg, sc.vp, md.opts, pair)
			if err != nil {
				md.putScratch(sc)
				return sz, err
			}
			sz += n
		}
	}
	md.putScratch(sc)
	return sz, nil
}

func (md *mapDesc) resolveEncProg(isKey bool) (*encProg, error) {
	var slot *atomic.Pointer[encProg]
	var t *defs.Type
	if isKey {
		slot = &md.kEncProg
		t = md.k
	} else {
		slot = &md.vEncProg
		t = md.v
	}
	if p := slot.Load(); p != nil {
		return p, nil
	}
	st := t.S
	if t.T == defs.T_pointer {
		st = t.V.S
	} else if (t.T == defs.T_list || t.T == defs.T_set) && t.V != nil && t.V.T == defs.T_pointer && t.V.V != nil && t.V.V.T == defs.T_struct {
		st = t.V.V.S
	}
	p, err := resolveEncoder(rtypeKey(st), st, md.opts)
	if err != nil {
		return nil, err
	}
	slot.Store(p)
	return p, nil
}

func measureElem(t *defs.Type, subMap *mapDesc, cached *encProg, p unsafe.Pointer, o opts.Options, pair *stringMapPair) (int, error) {
	if sz := fixedWireSize[t.Tag()]; sz > 0 {
		return sz, nil
	}
	switch t.T {
	case defs.T_string:
		return 4 + len(*(*string)(p)), nil
	case defs.T_binary:
		return 4 + len(*(*[]byte)(p)), nil
	case defs.T_pointer:
		ptr := *(*unsafe.Pointer)(p)
		if ptr == nil {
			return 1, nil // tSTOP for nil struct pointer inside map
		}
		prog := cached
		if prog == nil {
			var err error
			prog, err = resolveEncoder(rtypeKey(t.V.S), t.V.S, o)
			if err != nil {
				return 0, err
			}
		}
		return measureMapStruct(prog, ptr)
	case defs.T_map:
		if subMap == nil {
			subMap = newMapDesc(t, o)
		}
		return measureMapWithPair(subMap, *(*unsafe.Pointer)(p), pair)
	case defs.T_list, defs.T_set:
		type sliceHdr struct {
			data unsafe.Pointer
			len  int
			cap  int
		}
		sh := (*sliceHdr)(p)
		if sh.len == 0 {
			return 5, nil
		}
		if elemSz := fixedWireSize[t.V.Tag()]; elemSz > 0 {
			return 5 + sh.len*elemSz, nil
		}
		if t.V.T == defs.T_map && subMap != nil {
			n, err := measureMapList(subMap, *(*[]unsafe.Pointer)(p), pair)
			return 5 + n, err
		}
		sz := 5
		stride := t.V.S.Size()
		for i := 0; i < sh.len; i++ {
			ep := unsafe.Add(sh.data, uintptr(i)*stride)
			n, err := measureElem(t.V, subMap, nil, ep, o, pair)
			if err != nil {
				return sz, err
			}
			sz += n
		}
		return sz, nil
	default:
		prog := cached
		if prog == nil {
			var err error
			prog, err = resolveEncoder(rtypeKey(t.S), t.S, o)
			if err != nil {
				return 0, err
			}
		}
		return measureMapStruct(prog, p)
	}
}

func encodeStrSlice(buf []byte, s []string, isSet bool) (int, error) {
	if len(buf) < 5 {
		return 0, errNoMem
	}
	if isSet && len(s) > 1 && checkUnique(uniqueKindString, uintptr(unsafe.Pointer(unsafe.SliceData(s))), int64(len(s))) {
		return 0, errDuplicated
	}
	buf[0] = byte(defs.T_string)
	binary.BigEndian.PutUint32(buf[1:], uint32(len(s)))
	pos := 5
	for _, e := range s {
		if pos+4+len(e) > len(buf) {
			return pos, errNoMem
		}
		binary.BigEndian.PutUint32(buf[pos:], uint32(len(e)))
		pos += 4
		pos += copy(buf[pos:], e)
	}
	return pos, nil
}

func encodeI64Slice(buf []byte, s []int64, isSet bool) (int, error) {
	if len(buf) < 5 {
		return 0, errNoMem
	}
	if isSet && len(s) > 1 && checkUnique(uniqueKindI64, uintptr(unsafe.Pointer(unsafe.SliceData(s))), int64(len(s))) {
		return 0, errDuplicated
	}
	need := 5 + len(s)*8
	if len(buf) < need {
		return 0, errNoMem
	}
	buf[0] = byte(defs.T_i64)
	binary.BigEndian.PutUint32(buf[1:], uint32(len(s)))
	pos := 5
	for _, e := range s {
		binary.BigEndian.PutUint64(buf[pos:], uint64(e))
		pos += 8
	}
	return pos, nil
}

func encodeI32Slice(buf []byte, s []int32, isSet bool) (int, error) {
	if len(buf) < 5 {
		return 0, errNoMem
	}
	if isSet && len(s) > 1 && checkUnique(uniqueKindI32, uintptr(unsafe.Pointer(unsafe.SliceData(s))), int64(len(s))) {
		return 0, errDuplicated
	}
	need := 5 + len(s)*4
	if len(buf) < need {
		return 0, errNoMem
	}
	buf[0] = byte(defs.T_i32)
	binary.BigEndian.PutUint32(buf[1:], uint32(len(s)))
	pos := 5
	for _, e := range s {
		binary.BigEndian.PutUint32(buf[pos:], uint32(e))
		pos += 4
	}
	return pos, nil
}

func encodeMapWithPair(md *mapDesc, buf []byte, w thrift.NocopyWriter, rawMap unsafe.Pointer, pair *stringMapPair) (int, error) {
	mapPtr := unsafe.Pointer(&rawMap)
	if len(buf) < 6 {
		return 0, errNoMem
	}
	buf[0] = byte(md.kTag)
	buf[1] = byte(md.vTag)

	switch md.fast {
	case mapFastStrStr:
		m := *(*map[string]string)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		if md.inList && pair != nil && len(m) == 2 {
			if keys, x, y := pair.lookup(m); keys != nil {
				pos, err := writeStringEntry(buf, 6, keys.first, x)
				if err != nil {
					return pos, err
				}
				return writeStringEntry(buf, pos, keys.second, y)
			}
		}
		pos := 6
		left := len(m)
		for k, v := range m {
			var err error
			pos, err = writeStringEntry(buf, pos, k, v)
			if err != nil {
				return pos, err
			}
			left--
			if left == 0 {
				break
			}
		}
		return pos, nil
	case mapFastStrI64:
		m := *(*map[string]int64)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if md.vIsEnum {
			for k, v := range m {
				if pos+4+len(k)+4 > len(buf) {
					return pos, errNoMem
				}
				binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
				pos += 4
				pos += copy(buf[pos:], k)
				binary.BigEndian.PutUint32(buf[pos:], uint32(v))
				pos += 4
			}
		} else {
			for k, v := range m {
				if pos+4+len(k)+8 > len(buf) {
					return pos, errNoMem
				}
				binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
				pos += 4
				pos += copy(buf[pos:], k)
				binary.BigEndian.PutUint64(buf[pos:], uint64(v))
				pos += 8
			}
		}
		return pos, nil
	case mapFastStrI32:
		m := *(*map[string]int32)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+4+len(k)+4 > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
			pos += 4
			pos += copy(buf[pos:], k)
			binary.BigEndian.PutUint32(buf[pos:], uint32(v))
			pos += 4
		}
		return pos, nil
	case mapFastStrBool:
		m := *(*map[string]bool)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+4+len(k)+1 > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
			pos += 4
			pos += copy(buf[pos:], k)
			if v {
				buf[pos] = 1
			} else {
				buf[pos] = 0
			}
			pos++
		}
		return pos, nil
	case mapFastStrF64:
		m := *(*map[string]float64)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+4+len(k)+8 > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
			pos += 4
			pos += copy(buf[pos:], k)
			binary.BigEndian.PutUint64(buf[pos:], math.Float64bits(v))
			pos += 8
		}
		return pos, nil
	case mapFastStrBin:
		m := *(*map[string][]byte)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+4+len(k)+4+len(v) > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
			pos += 4
			pos += copy(buf[pos:], k)
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(v)))
			pos += 4
			pos += copy(buf[pos:], v)
		}
		return pos, nil
	case mapFastI64Str:
		m := *(*map[int64]string)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if md.kIsEnum {
			for k, v := range m {
				if pos+4+4+len(v) > len(buf) {
					return pos, errNoMem
				}
				binary.BigEndian.PutUint32(buf[pos:], uint32(k))
				pos += 4
				binary.BigEndian.PutUint32(buf[pos:], uint32(len(v)))
				pos += 4
				pos += copy(buf[pos:], v)
			}
		} else {
			for k, v := range m {
				if pos+8+4+len(v) > len(buf) {
					return pos, errNoMem
				}
				binary.BigEndian.PutUint64(buf[pos:], uint64(k))
				pos += 8
				binary.BigEndian.PutUint32(buf[pos:], uint32(len(v)))
				pos += 4
				pos += copy(buf[pos:], v)
			}
		}
		return pos, nil
	case mapFastI64I64:
		m := *(*map[int64]int64)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		switch {
		case !md.kIsEnum && !md.vIsEnum:
			if pos+len(m)*16 > len(buf) {
				return pos, errNoMem
			}
			for k, v := range m {
				binary.BigEndian.PutUint64(buf[pos:], uint64(k))
				binary.BigEndian.PutUint64(buf[pos+8:], uint64(v))
				pos += 16
			}
		case md.kIsEnum && md.vIsEnum:
			if pos+len(m)*8 > len(buf) {
				return pos, errNoMem
			}
			for k, v := range m {
				binary.BigEndian.PutUint32(buf[pos:], uint32(k))
				binary.BigEndian.PutUint32(buf[pos+4:], uint32(v))
				pos += 8
			}
		case md.kIsEnum:
			if pos+len(m)*12 > len(buf) {
				return pos, errNoMem
			}
			for k, v := range m {
				binary.BigEndian.PutUint32(buf[pos:], uint32(k))
				binary.BigEndian.PutUint64(buf[pos+4:], uint64(v))
				pos += 12
			}
		default:
			if pos+len(m)*12 > len(buf) {
				return pos, errNoMem
			}
			for k, v := range m {
				binary.BigEndian.PutUint64(buf[pos:], uint64(k))
				binary.BigEndian.PutUint32(buf[pos+8:], uint32(v))
				pos += 12
			}
		}
		return pos, nil
	case mapFastI64I32:
		m := *(*map[int64]int32)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if md.kIsEnum {
			if pos+len(m)*8 > len(buf) {
				return pos, errNoMem
			}
			for k, v := range m {
				binary.BigEndian.PutUint32(buf[pos:], uint32(k))
				binary.BigEndian.PutUint32(buf[pos+4:], uint32(v))
				pos += 8
			}
		} else {
			if pos+len(m)*12 > len(buf) {
				return pos, errNoMem
			}
			for k, v := range m {
				binary.BigEndian.PutUint64(buf[pos:], uint64(k))
				binary.BigEndian.PutUint32(buf[pos+8:], uint32(v))
				pos += 12
			}
		}
		return pos, nil
	case mapFastI64I16:
		m := *(*map[int64]int16)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if md.kIsEnum {
			if pos+len(m)*6 > len(buf) {
				return pos, errNoMem
			}
			for k, v := range m {
				binary.BigEndian.PutUint32(buf[pos:], uint32(k))
				binary.BigEndian.PutUint16(buf[pos+4:], uint16(v))
				pos += 6
			}
		} else {
			if pos+len(m)*10 > len(buf) {
				return pos, errNoMem
			}
			for k, v := range m {
				binary.BigEndian.PutUint64(buf[pos:], uint64(k))
				binary.BigEndian.PutUint16(buf[pos+8:], uint16(v))
				pos += 10
			}
		}
		return pos, nil
	case mapFastI32Str:
		m := *(*map[int32]string)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+4+4+len(v) > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(k))
			pos += 4
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(v)))
			pos += 4
			pos += copy(buf[pos:], v)
		}
		return pos, nil
	case mapFastI16I16:
		m := *(*map[int16]int16)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if pos+len(m)*4 > len(buf) {
			return pos, errNoMem
		}
		for k, v := range m {
			binary.BigEndian.PutUint16(buf[pos:], uint16(k))
			binary.BigEndian.PutUint16(buf[pos+2:], uint16(v))
			pos += 4
		}
		return pos, nil
	case mapFastI32I32:
		m := *(*map[int32]int32)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if pos+len(m)*8 > len(buf) {
			return pos, errNoMem
		}
		for k, v := range m {
			binary.BigEndian.PutUint32(buf[pos:], uint32(k))
			binary.BigEndian.PutUint32(buf[pos+4:], uint32(v))
			pos += 8
		}
		return pos, nil
	case mapFastI32I64:
		m := *(*map[int32]int64)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if md.vIsEnum {
			if pos+len(m)*8 > len(buf) {
				return pos, errNoMem
			}
			for k, v := range m {
				binary.BigEndian.PutUint32(buf[pos:], uint32(k))
				binary.BigEndian.PutUint32(buf[pos+4:], uint32(v))
				pos += 8
			}
		} else {
			if pos+len(m)*12 > len(buf) {
				return pos, errNoMem
			}
			for k, v := range m {
				binary.BigEndian.PutUint32(buf[pos:], uint32(k))
				binary.BigEndian.PutUint64(buf[pos+4:], uint64(v))
				pos += 12
			}
		}
		return pos, nil
	case mapFastI16Str:
		m := *(*map[int16]string)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+2+4+len(v) > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint16(buf[pos:], uint16(k))
			pos += 2
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(v)))
			pos += 4
			pos += copy(buf[pos:], v)
		}
		return pos, nil
	case mapFastI8Str:
		m := *(*map[int8]string)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+1+4+len(v) > len(buf) {
				return pos, errNoMem
			}
			buf[pos] = byte(k)
			pos++
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(v)))
			pos += 4
			pos += copy(buf[pos:], v)
		}
		return pos, nil
	case mapFastStrListStr:
		m := *(*map[string][]string)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+4+len(k) > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
			pos += 4
			pos += copy(buf[pos:], k)
			n, err := encodeStrSlice(buf[pos:], v, md.vIsSet)
			if err != nil {
				return pos + n, err
			}
			pos += n
		}
		return pos, nil
	case mapFastI64ListStr:
		m := *(*map[int64][]string)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+8 > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint64(buf[pos:], uint64(k))
			pos += 8
			n, err := encodeStrSlice(buf[pos:], v, md.vIsSet)
			if err != nil {
				return pos + n, err
			}
			pos += n
		}
		return pos, nil
	case mapFastI32ListStr:
		m := *(*map[int32][]string)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+4 > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(k))
			pos += 4
			n, err := encodeStrSlice(buf[pos:], v, md.vIsSet)
			if err != nil {
				return pos + n, err
			}
			pos += n
		}
		return pos, nil
	case mapFastStrListI64:
		m := *(*map[string][]int64)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+4+len(k) > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
			pos += 4
			pos += copy(buf[pos:], k)
			n, err := encodeI64Slice(buf[pos:], v, md.vIsSet)
			if err != nil {
				return pos + n, err
			}
			pos += n
		}
		return pos, nil
	case mapFastStrListI32:
		m := *(*map[string][]int32)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+4+len(k) > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
			pos += 4
			pos += copy(buf[pos:], k)
			n, err := encodeI32Slice(buf[pos:], v, md.vIsSet)
			if err != nil {
				return pos + n, err
			}
			pos += n
		}
		return pos, nil
	case mapFastI64ListI64:
		m := *(*map[int64][]int64)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+8 > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint64(buf[pos:], uint64(k))
			pos += 8
			n, err := encodeI64Slice(buf[pos:], v, md.vIsSet)
			if err != nil {
				return pos + n, err
			}
			pos += n
		}
		return pos, nil
	case mapFastI64ListI32:
		m := *(*map[int64][]int32)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+8 > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint64(buf[pos:], uint64(k))
			pos += 8
			n, err := encodeI32Slice(buf[pos:], v, md.vIsSet)
			if err != nil {
				return pos + n, err
			}
			pos += n
		}
		return pos, nil
	case mapFastI64Bool:
		m := *(*map[int64]bool)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if pos+len(m)*9 > len(buf) {
			return pos, errNoMem
		}
		for k, v := range m {
			binary.BigEndian.PutUint64(buf[pos:], uint64(k))
			if v {
				buf[pos+8] = 1
			} else {
				buf[pos+8] = 0
			}
			pos += 9
		}
		return pos, nil
	case mapFastI64F64:
		m := *(*map[int64]float64)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if pos+len(m)*16 > len(buf) {
			return pos, errNoMem
		}
		for k, v := range m {
			binary.BigEndian.PutUint64(buf[pos:], uint64(k))
			binary.BigEndian.PutUint64(buf[pos+8:], math.Float64bits(v))
			pos += 16
		}
		return pos, nil
	case mapFastI32Bool:
		m := *(*map[int32]bool)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if pos+len(m)*5 > len(buf) {
			return pos, errNoMem
		}
		for k, v := range m {
			binary.BigEndian.PutUint32(buf[pos:], uint32(k))
			if v {
				buf[pos+4] = 1
			} else {
				buf[pos+4] = 0
			}
			pos += 5
		}
		return pos, nil
	case mapFastI32F64:
		m := *(*map[int32]float64)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		if pos+len(m)*12 > len(buf) {
			return pos, errNoMem
		}
		for k, v := range m {
			binary.BigEndian.PutUint32(buf[pos:], uint32(k))
			binary.BigEndian.PutUint64(buf[pos+4:], math.Float64bits(v))
			pos += 12
		}
		return pos, nil
	case mapFastI64Bin:
		m := *(*map[int64][]byte)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+8+4+len(v) > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint64(buf[pos:], uint64(k))
			pos += 8
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(v)))
			pos += 4
			pos += copy(buf[pos:], v)
		}
		return pos, nil
	case mapFastI32Bin:
		m := *(*map[int32][]byte)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		for k, v := range m {
			if pos+4+4+len(v) > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(k))
			pos += 4
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(v)))
			pos += 4
			pos += copy(buf[pos:], v)
		}
		return pos, nil
	case mapFastI64Ptr:
		m := *(*map[int64]unsafe.Pointer)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		if len(m) == 0 {
			return 6, nil
		}
		pos := 6
		kSize := 8
		if md.kIsEnum {
			kSize = 4
		}
		if md.v.T == defs.T_map {
			for k, v := range m {
				if pos+kSize > len(buf) {
					return pos, errNoMem
				}
				if md.kIsEnum {
					binary.BigEndian.PutUint32(buf[pos:], uint32(k))
				} else {
					binary.BigEndian.PutUint64(buf[pos:], uint64(k))
				}
				pos += kSize
				n, err := encodeMapWithPair(md.vMapDesc, buf[pos:], w, v, pair)
				if err != nil {
					return pos + n, err
				}
				pos += n
			}
			return pos, nil
		}
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return pos, err
		}
		for k, v := range m {
			if pos+kSize > len(buf) {
				return pos, errNoMem
			}
			if md.kIsEnum {
				binary.BigEndian.PutUint32(buf[pos:], uint32(k))
			} else {
				binary.BigEndian.PutUint64(buf[pos:], uint64(k))
			}
			pos += kSize
			if v == nil {
				if pos >= len(buf) {
					return pos, errNoMem
				}
				buf[pos] = 0
				pos++
				continue
			}
			n, err := encodeMapStruct(vProg, buf[pos:], w, v)
			if err != nil {
				return pos + n, err
			}
			pos += n
		}
		return pos, nil
	case mapFastI32Ptr:
		m := *(*map[int32]unsafe.Pointer)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		if len(m) == 0 {
			return 6, nil
		}
		pos := 6
		if md.v.T == defs.T_map {
			for k, v := range m {
				if pos+4 > len(buf) {
					return pos, errNoMem
				}
				binary.BigEndian.PutUint32(buf[pos:], uint32(k))
				pos += 4
				n, err := encodeMapWithPair(md.vMapDesc, buf[pos:], w, v, pair)
				if err != nil {
					return pos + n, err
				}
				pos += n
			}
			return pos, nil
		}
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return pos, err
		}
		for k, v := range m {
			if pos+4 > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(k))
			pos += 4
			if v == nil {
				if pos >= len(buf) {
					return pos, errNoMem
				}
				buf[pos] = 0
				pos++
				continue
			}
			n, err := encodeMapStruct(vProg, buf[pos:], w, v)
			if err != nil {
				return pos + n, err
			}
			pos += n
		}
		return pos, nil
	case mapFastStrPtr:
		m := *(*map[string]unsafe.Pointer)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		if len(m) == 0 {
			return 6, nil
		}
		pos := 6
		if md.v.T == defs.T_map {
			for k, v := range m {
				if pos+4+len(k) > len(buf) {
					return pos, errNoMem
				}
				binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
				pos += 4
				pos += copy(buf[pos:], k)
				n, err := encodeMapWithPair(md.vMapDesc, buf[pos:], w, v, pair)
				if err != nil {
					return pos + n, err
				}
				pos += n
			}
			return pos, nil
		}
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return pos, err
		}
		for k, v := range m {
			if pos+4+len(k) > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
			pos += 4
			pos += copy(buf[pos:], k)
			if v == nil {
				if pos >= len(buf) {
					return pos, errNoMem
				}
				buf[pos] = 0
				pos++
				continue
			}
			n, err := encodeMapStruct(vProg, buf[pos:], w, v)
			if err != nil {
				return pos + n, err
			}
			pos += n
		}
		return pos, nil
	case mapFastI32ListRef:
		m := *(*map[int32][]unsafe.Pointer)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		pos := 6
		var child *encProg
		for k, row := range m {
			if len(buf)-pos < 4 {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(k))
			pos += 4
			start := pos
			if len(buf)-pos < 5 {
				return start, errNoMem
			}
			buf[pos] = byte(md.v.V.Tag())
			binary.BigEndian.PutUint32(buf[pos+1:], uint32(len(row)))
			pos += 5
			if md.vMapDesc != nil {
				n, err := encodeMapList(md.vMapDesc, buf[pos:], w, row, pair)
				if err != nil {
					return start, err
				}
				pos += n
				continue
			}
			for _, el := range row {
				if el == nil {
					if pos == len(buf) {
						return start, errNoMem
					}
					buf[pos] = 0
					pos++
					continue
				}
				if child == nil {
					var err error
					if child, err = md.resolveEncProg(false); err != nil {
						return start, err
					}
				}
				n, err := encodeMapStruct(child, buf[pos:], w, el)
				if err != nil {
					return start, err
				}
				pos += n
			}
		}
		return pos, nil
	case mapFastI64ListPtr:
		m := *(*map[int64][]unsafe.Pointer)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		if len(m) == 0 {
			return 6, nil
		}
		pos := 6
		kSize := 8
		if md.kIsEnum {
			kSize = 4
		}
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return pos, err
		}
		for k, list := range m {
			if pos+kSize+5 > len(buf) {
				return pos, errNoMem
			}
			if md.kIsEnum {
				binary.BigEndian.PutUint32(buf[pos:], uint32(k))
			} else {
				binary.BigEndian.PutUint64(buf[pos:], uint64(k))
			}
			pos += kSize
			buf[pos] = byte(defs.T_struct)
			binary.BigEndian.PutUint32(buf[pos+1:], uint32(len(list)))
			pos += 5
			for _, ep := range list {
				if ep == nil {
					if pos >= len(buf) {
						return pos, errNoMem
					}
					buf[pos] = 0
					pos++
					continue
				}
				n, err := encodeMapStruct(vProg, buf[pos:], w, ep)
				if err != nil {
					return pos + n, err
				}
				pos += n
			}
		}
		return pos, nil
	case mapFastStrListPtr:
		m := *(*map[string][]unsafe.Pointer)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		if len(m) == 0 {
			return 6, nil
		}
		pos := 6
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return pos, err
		}
		for k, list := range m {
			if pos+4+len(k)+5 > len(buf) {
				return pos, errNoMem
			}
			binary.BigEndian.PutUint32(buf[pos:], uint32(len(k)))
			pos += 4
			pos += copy(buf[pos:], k)
			buf[pos] = byte(defs.T_struct)
			binary.BigEndian.PutUint32(buf[pos+1:], uint32(len(list)))
			pos += 5
			for _, ep := range list {
				if ep == nil {
					if pos >= len(buf) {
						return pos, errNoMem
					}
					buf[pos] = 0
					pos++
					continue
				}
				n, err := encodeMapStruct(vProg, buf[pos:], w, ep)
				if err != nil {
					return pos + n, err
				}
				pos += n
			}
		}
		return pos, nil
	case mapFastPtrPtr:
		m := *(*map[unsafe.Pointer]unsafe.Pointer)(mapPtr)
		binary.BigEndian.PutUint32(buf[2:], uint32(len(m)))
		if len(m) == 0 {
			return 6, nil
		}
		pos := 6
		kProg, err := md.resolveEncProg(true)
		if err != nil {
			return pos, err
		}
		if md.v.T == defs.T_map {
			for k, v := range m {
				if k == nil {
					if pos >= len(buf) {
						return pos, errNoMem
					}
					buf[pos] = 0
					pos++
				} else {
					kn, err := encodeMapStruct(kProg, buf[pos:], w, k)
					if err != nil {
						return pos + kn, err
					}
					pos += kn
				}
				vn, err := encodeMapWithPair(md.vMapDesc, buf[pos:], w, v, pair)
				if err != nil {
					return pos + vn, err
				}
				pos += vn
			}
			return pos, nil
		}
		vProg, err := md.resolveEncProg(false)
		if err != nil {
			return pos, err
		}
		for k, v := range m {
			if k == nil {
				if pos >= len(buf) {
					return pos, errNoMem
				}
				buf[pos] = 0
				pos++
			} else {
				kn, err := encodeMapStruct(kProg, buf[pos:], w, k)
				if err != nil {
					return pos + kn, err
				}
				pos += kn
			}
			if v == nil {
				if pos >= len(buf) {
					return pos, errNoMem
				}
				buf[pos] = 0
				pos++
			} else {
				vn, err := encodeMapStruct(vProg, buf[pos:], w, v)
				if err != nil {
					return pos + vn, err
				}
				pos += vn
			}
		}
		return pos, nil
	}

	// General SwissMap-safe path (zero reflect.NewAt / ptrTo, zero defer).
	if rawMap == nil {
		binary.BigEndian.PutUint32(buf[2:], 0)
		return 6, nil
	}
	sc := md.getScratch()
	*(*unsafe.Pointer)(sc.mp) = rawMap
	cnt := sc.mv.Len()
	if cnt == 0 {
		md.putScratch(sc)
		binary.BigEndian.PutUint32(buf[2:], 0)
		return 6, nil
	}
	binary.BigEndian.PutUint32(buf[2:], uint32(cnt))
	pos := 6

	var kProg, vProg *encProg
	var err error
	if md.k.T == defs.T_struct || (md.k.T == defs.T_pointer && md.k.V.T == defs.T_struct) {
		if kProg, err = md.resolveEncProg(true); err != nil {
			md.putScratch(sc)
			return pos, err
		}
	}
	if md.v.T == defs.T_struct || (md.v.T == defs.T_pointer && md.v.V.T == defs.T_struct) {
		if vProg, err = md.resolveEncProg(false); err != nil {
			md.putScratch(sc)
			return pos, err
		}
	}

	sc.iter.Reset(sc.mv)
	for sc.iter.Next() {
		sc.kv.SetIterKey(&sc.iter)
		n, err := encodeElem(md.k, md.kMapDesc, kProg, buf[pos:], w, sc.kp, md.opts, pair)
		if err != nil {
			md.putScratch(sc)
			return pos, err
		}
		pos += n

		sc.vv.SetIterValue(&sc.iter)
		n, err = encodeElem(md.v, md.vMapDesc, vProg, buf[pos:], w, sc.vp, md.opts, pair)
		if err != nil {
			md.putScratch(sc)
			return pos, err
		}
		pos += n
	}
	md.putScratch(sc)
	return pos, nil
}

func encodeElem(t *defs.Type, subMap *mapDesc, cached *encProg, buf []byte, w thrift.NocopyWriter, p unsafe.Pointer, o opts.Options, pair *stringMapPair) (int, error) {
	switch t.T {
	case defs.T_bool, defs.T_i8:
		if len(buf) < 1 {
			return 0, errNoMem
		}
		buf[0] = *(*byte)(p)
		return 1, nil
	case defs.T_i16:
		if len(buf) < 2 {
			return 0, errNoMem
		}
		binary.BigEndian.PutUint16(buf, *(*uint16)(p))
		return 2, nil
	case defs.T_i32:
		if len(buf) < 4 {
			return 0, errNoMem
		}
		binary.BigEndian.PutUint32(buf, *(*uint32)(p))
		return 4, nil
	case defs.T_enum:
		if len(buf) < 4 {
			return 0, errNoMem
		}
		binary.BigEndian.PutUint32(buf, uint32(*(*int64)(p)))
		return 4, nil
	case defs.T_i64, defs.T_double:
		if len(buf) < 8 {
			return 0, errNoMem
		}
		binary.BigEndian.PutUint64(buf, *(*uint64)(p))
		return 8, nil
	case defs.T_string:
		s := *(*string)(p)
		if len(buf) < 4+len(s) {
			return 0, errNoMem
		}
		binary.BigEndian.PutUint32(buf, uint32(len(s)))
		copy(buf[4:], s)
		return 4 + len(s), nil
	case defs.T_binary:
		b := *(*[]byte)(p)
		if len(buf) < 4+len(b) {
			return 0, errNoMem
		}
		binary.BigEndian.PutUint32(buf, uint32(len(b)))
		copy(buf[4:], b)
		return 4 + len(b), nil
	case defs.T_pointer:
		ptr := *(*unsafe.Pointer)(p)
		if ptr == nil {
			if len(buf) < 1 {
				return 0, errNoMem
			}
			buf[0] = 0
			return 1, nil
		}
		prog := cached
		if prog == nil {
			var err error
			prog, err = resolveEncoder(rtypeKey(t.V.S), t.V.S, o)
			if err != nil {
				return 0, err
			}
		}
		return encodeMapStruct(prog, buf, w, ptr)
	case defs.T_map:
		if subMap == nil {
			subMap = newMapDesc(t, o)
		}
		return encodeMapWithPair(subMap, buf, w, *(*unsafe.Pointer)(p), pair)
	case defs.T_list, defs.T_set:
		if len(buf) < 5 {
			return 0, errNoMem
		}
		type sliceHdr struct {
			data unsafe.Pointer
			len  int
			cap  int
		}
		sh := (*sliceHdr)(p)
		buf[0] = byte(t.V.Tag())
		binary.BigEndian.PutUint32(buf[1:], uint32(sh.len))
		if sh.len == 0 {
			return 5, nil
		}
		if t.T == defs.T_set {
			if uk := uniqueKindFor(t.V); uk >= 0 && checkUnique(uk, uintptr(sh.data), int64(sh.len)) {
				return 5, errDuplicated
			}
		}
		pos := 5
		if t.V.T == defs.T_map && subMap != nil {
			n, err := encodeMapList(subMap, buf[pos:], w, *(*[]unsafe.Pointer)(p), pair)
			return pos + n, err
		}
		// Preserve the element-by-element error offset on a short buffer.
		if width := fixedWireSize[t.V.Tag()]; width > 0 && sh.len <= (len(buf)-pos)/width {
			switch t.V.T {
			case defs.T_i8, defs.T_bool:
				return pos + copy(buf[pos:], unsafe.Slice((*byte)(sh.data), sh.len)), nil
			case defs.T_i16:
				for _, v := range unsafe.Slice((*uint16)(sh.data), sh.len) {
					binary.BigEndian.PutUint16(buf[pos:], v)
					pos += 2
				}
				return pos, nil
			case defs.T_i32:
				for _, v := range unsafe.Slice((*uint32)(sh.data), sh.len) {
					binary.BigEndian.PutUint32(buf[pos:], v)
					pos += 4
				}
				return pos, nil
			case defs.T_enum:
				for _, v := range unsafe.Slice((*uint64)(sh.data), sh.len) {
					binary.BigEndian.PutUint32(buf[pos:], uint32(v))
					pos += 4
				}
				return pos, nil
			case defs.T_i64, defs.T_double:
				for _, v := range unsafe.Slice((*uint64)(sh.data), sh.len) {
					binary.BigEndian.PutUint64(buf[pos:], v)
					pos += 8
				}
				return pos, nil
			}
		}
		stride := t.V.S.Size()
		for i := 0; i < sh.len; i++ {
			ep := unsafe.Add(sh.data, uintptr(i)*stride)
			n, err := encodeElem(t.V, subMap, nil, buf[pos:], w, ep, o, pair)
			if err != nil {
				return pos, err
			}
			pos += n
		}
		return pos, nil
	default:
		prog := cached
		if prog == nil {
			var err error
			prog, err = resolveEncoder(rtypeKey(t.S), t.S, o)
			if err != nil {
				return 0, err
			}
		}
		return encodeMapStruct(prog, buf, w, p)
	}
}
