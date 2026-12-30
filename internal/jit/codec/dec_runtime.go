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
	"fmt"
	"math"
	"math/bits"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/cloudwego/frugal/internal/defs"
	"github.com/cloudwego/frugal/internal/jit/mem"
	"github.com/cloudwego/frugal/internal/jit/vm"
	"github.com/cloudwego/frugal/internal/opts"
)

var (
	DecMissCount uint64
	DecTypeCount uint64

	decCache = newDecProgCache()

	zeroBytes     = make([]byte, 0)
	zeroSliceBase = unsafe.Pointer(unsafe.SliceData(zeroBytes))
	emptyStrSlice = make([]string, 0)
	emptyI64Slice = make([]int64, 0)
	emptyI32Slice = make([]int32, 0)
	emptyPtrSlice = make([]unsafe.Pointer, 0)
)

type sliceHeader struct {
	data unsafe.Pointer
	len  int
	cap  int
}

// DecodeError reports an invalid destination value passed to DecodeObject.
type DecodeError struct {
	vt reflect.Type
}

func (e DecodeError) Error() string {
	if e.vt == nil {
		return "frugal: unmarshal to nil interface"
	}
	if e.vt.Kind() == reflect.Pointer {
		return "frugal: unmarshal to nil " + e.vt.String()
	}
	return "frugal: unmarshal to non-pointer " + e.vt.String()
}

type decodeLeaf struct {
	pc          uintptr
	minSize     int
	lenOff      int // wire offset of the payload length, zero for scalar-only frames
	fieldOff    uintptr
	binary      bool
	fillsStruct bool // a hit replaces every Go field, including non-optional fields
}

// The JIT validates headers and stores only scalars. Go owns the single
// payload allocation and its pointer write. Zero means retry with the normal decoder.
func (l *decodeLeaf) try(buf []byte, dst unsafe.Pointer, slab *noscanSlab) int {
	if len(buf) < l.minSize {
		return 0
	}
	var size int
	if l.lenOff != 0 {
		size = int(int32(binary.BigEndian.Uint32(buf[l.lenOff:])))
		if size < 0 || size > len(buf)-l.minSize {
			return 0
		}
	}
	args := struct {
		buf, dst unsafe.Pointer
		size     int
	}{unsafe.Pointer(unsafe.SliceData(buf)), dst, size}
	if vm.Enter(l.pc, unsafe.Pointer(&args)) != vm.ExitDone {
		return 0
	}
	if l.lenOff != 0 {
		start := l.lenOff + 4
		payload := buf[start : start+size]
		if l.binary {
			*(*[]byte)(unsafe.Add(dst, l.fieldOff)) = slab.allocBytes(payload)
		} else {
			*(*string)(unsafe.Add(dst, l.fieldOff)) = slab.allocString(payload)
		}
	}
	return l.minSize + size
}

type decProg struct {
	canStop    bool // a leading STOP needs no initialization or required checks
	leaf       decodeLeaf
	entryPC    uintptr
	vt         reflect.Type   // element type T (caller passes *T)
	arenaTypes []reflect.Type // lazily allocated groups of compatible struct pointers
	maps       []*mapDesc
	defers     []reflect.Type
	derefTypes []derefDesc
	slices     []sliceAllocDesc
	initFns    []defs.DefaultInitializer
	reqs       []reqDesc
	topInit    defs.DefaultInitializer
	opts       opts.Options
	reusePlan  atomic.Pointer[reusePlan]
}

// Each group has at most four slots and retains at most four times
// the smallest selected struct. Allocate each group only on first use.
func buildDerefArenas(derefs []derefDesc) []reflect.Type {
	var groups []reflect.Type
	for id := 0; id < vm.DecArenaCap; id++ {
		at := buildDerefArena(derefs, uint8(id))
		if at == nil {
			break
		}
		groups = append(groups, at)
	}
	return groups
}

// buildDerefArena synthesizes a single GC-exact Go struct type via reflect.StructOf
// for compatible pointer-to-struct slots. An interior pointer keeps the
// entire arena alive, so bound the allocation by the smallest selected slot.
func buildDerefArena(derefs []derefDesc, id uint8) reflect.Type {
	const (
		maxSlotSize        = 2048
		maxArenaSizeFactor = 4
	)
	var idxs []int
	var total uintptr
	smallest := uintptr(maxSlotSize)
	for i := range derefs {
		dd := &derefs[i]
		if dd.inArena || dd.kind != derefGeneric || dd.rt.Kind() != reflect.Struct {
			continue
		}
		sz := dd.rt.Size()
		if sz == 0 || sz > maxSlotSize {
			continue
		}
		nextSmallest := smallest
		if sz < nextSmallest {
			nextSmallest = sz
		}
		if total+sz > maxArenaSizeFactor*nextSmallest {
			continue
		}
		idxs = append(idxs, i)
		total += sz
		smallest = nextSmallest
	}
	if len(idxs) < 2 {
		return nil
	}
	fields := make([]reflect.StructField, len(idxs))
	for k, idx := range idxs {
		fields[k] = reflect.StructField{
			Name: fmt.Sprintf("F%d", k),
			Type: derefs[idx].rt,
		}
	}
	at := reflect.StructOf(fields)
	if at.Size() > maxArenaSizeFactor*smallest {
		return nil
	}
	for k, idx := range idxs {
		derefs[idx].inArena = true
		derefs[idx].arenaID = id
		derefs[idx].arenaBit = 1 << (int(id)*4 + k)
		derefs[idx].arenaOff = at.Field(k).Offset
	}
	return at
}

type ifaceHeader struct {
	tab  uintptr
	data unsafe.Pointer
}

func callInitDefault(tmpl defs.DefaultInitializer, dst unsafe.Pointer) {
	fn := tmpl
	(*ifaceHeader)(unsafe.Pointer(&fn)).data = dst
	fn.InitDefault()
}

// decodeWord is only used for the main decoder. The shared trampoline
// can return ordinary values, including byte counts, for other programs.
// A resumed packed exit has a nonzero high word and an optional descriptor.
// Ordinary exits use the context instead, even in a mixed program.
type decodeWord int

func (r decodeWord) code() int {
	if packedDecode {
		return int(uint8(r))
	}
	return int(r)
}

func (r decodeWord) resume(ctx *vm.DecodeCtx) uintptr {
	if packedDecode && uint(r) > 255 {
		return uintptr(r) >> 32
	}
	return uintptr(ctx.ResumeOff)
}

// Only static IR descriptor indexes use this method. Dynamic arguments
// such as a byte count or a list length always remain in ctx.
func (r decodeWord) descriptor(ctx *vm.DecodeCtx) int64 {
	if packedDecode && uint(r) > 255 {
		return int64(uint32(r) >> 8)
	}
	return ctx.Arg0
}

// Keep the old bound on simultaneous assemblies. All type resolution
// and user initializers have finished before the assembler takes this lock.
var assembleDecoder sync.Mutex

func loadDecoder(ir *decIR, elemType reflect.Type, o opts.Options) (*decProg, error) {
	assembleDecoder.Lock()
	defer assembleDecoder.Unlock()
	arenaTypes := buildDerefArenas(ir.derefTypes)
	code, err := emitDecoderNative(ir)
	if err != nil {
		return nil, err
	}
	// Use a single mapping for both entries. The main program's
	// relative jumps and resume offsets are unchanged.
	var leaf decodeLeaf
	mainSize := len(code)
	if runtime.GOARCH == "amd64" && len(ir.leafFields) != 0 {
		var extra []byte
		extra, leaf = emitDecodeLeafAMD64(ir.leafFields)
		code = append(code, extra...)
	}
	pc, err := mem.Load(code)
	if err != nil {
		return nil, err
	}
	if leaf.minSize != 0 {
		leaf.pc = pc + uintptr(mainSize)
		leaf.fillsStruct = elemType.Kind() == reflect.Struct && len(ir.leafFields) == elemType.NumField()
	}
	atomic.AddUint64(&DecTypeCount, 1)
	return &decProg{
		canStop:    elemType.Kind() == reflect.Struct && ir.topInit == nil && len(ir.reqs) == 0,
		entryPC:    pc,
		leaf:       leaf,
		vt:         elemType,
		arenaTypes: arenaTypes,
		maps:       ir.maps,
		defers:     ir.defers,
		derefTypes: ir.derefTypes,
		slices:     ir.slices,
		initFns:    ir.initFns,
		reqs:       ir.reqs,
		topInit:    ir.topInit,
		opts:       o,
	}, nil
}

func resolveDecoder(elemKey uintptr, elemType reflect.Type, o opts.Options) (*decProg, error) {
	if p, ok := decCache.get(elemKey); ok {
		return p, nil
	}
	atomic.AddUint64(&DecMissCount, 1)
	p, err := decCache.getOrCompute(elemKey, func() (*decProg, error) {
		ir, _, err := compileDecoderIR(elemType, o)
		if err != nil {
			return nil, err
		}
		return loadDecoder(ir, elemType, o)
	})
	return p, err
}

// PretouchDecoder compiles elemType ahead of time and returns deferred child types.
func PretouchDecoder(elemType reflect.Type, o opts.Options) (map[reflect.Type]struct{}, error) {
	key := rtypeKey(elemType)
	if _, ok := decCache.get(key); ok {
		return nil, nil
	}
	var defers map[reflect.Type]struct{}
	_, err := decCache.getOrCompute(key, func() (*decProg, error) {
		ir, d, err := compileDecoderIR(elemType, o)
		if err != nil {
			return nil, err
		}
		defers = d
		return loadDecoder(ir, elemType, o)
	})
	return defers, err
}

// --- Noscan Bump-Allocator Slab (100% standard Go, zero linkname) ---

const (
	defaultSlabSize   = 4096
	defaultStrSlabLen = 64
	inlineObjsCap     = 16
	maxPooledObjsCap  = 256
	maxCachedCtxDepth = 4
)

type noscanSlab struct {
	buf      []byte
	pos      int
	strBuf   []string
	strPos   int
	reusable bool
}

func (s *noscanSlab) allocStrSlot() unsafe.Pointer {
	if s.strPos >= len(s.strBuf) {
		sz := defaultStrSlabLen
		if s.reusable && len(s.strBuf) > 0 {
			sz = len(s.strBuf) * 2
		}
		s.strBuf = make([]string, sz)
		s.strPos = 0
	}
	p := unsafe.Pointer(&s.strBuf[s.strPos])
	s.strPos++
	return p
}

type decCtxBuf struct {
	ctx      vm.DecodeCtx
	objs     []unsafe.Pointer
	next     *decCtxBuf
	reqMasks [][]uint64
}

func (b *decCtxBuf) getChild(depth int) *decCtxBuf {
	if depth < maxCachedCtxDepth {
		if b.next == nil {
			b.next = &decCtxBuf{}
		}
		return b.next
	}
	return &decCtxBuf{}
}

func (b *decCtxBuf) releaseObjs(objs []unsafe.Pointer) {
	for i := range objs {
		objs[i] = nil
	}
	if cap(objs) <= maxPooledObjsCap {
		b.objs = objs[:0]
	} else {
		b.objs = nil
	}
}

// One checkout covers both the VM state and the allocation cursors.
// Never rewind the cursors when returning a worker. Earlier results can
// still refer to the used prefixes, including the *string slots.
type decWorker struct {
	ctx  decCtxBuf
	slab noscanSlab
}

var decWorkers = sync.Pool{
	New: func() any {
		return &decWorker{slab: noscanSlab{buf: make([]byte, defaultSlabSize)}}
	},
}

// A large primitive list can consume an entire dedicated allocation.
// Drop it before pooling, including on errors. Resetting the cursor alone
// would let a later decode overwrite a result still held by the caller.
func (w *decWorker) releaseLargePage() {
	if cap(w.slab.buf) > defaultSlabSize {
		w.slab.buf = nil
		w.slab.pos = 0
	}
}

func (s *noscanSlab) ensure(need, align int) {
	if align < 1 {
		align = 1
	}
	aligned := (s.pos + align - 1) &^ (align - 1)
	if aligned+need <= len(s.buf) {
		s.pos = aligned
		return
	}
	sz := defaultSlabSize
	if s.reusable && len(s.buf) > 0 {
		sz = len(s.buf) * 2
	}
	if need > sz {
		sz = need
	}
	s.buf = make([]byte, sz)
	s.pos = 0
}

func (s *noscanSlab) allocString(src []byte) string {
	n := len(src)
	if n == 0 {
		return ""
	}
	if !s.reusable && n > defaultSlabSize/2 {
		return string(src)
	}
	if n > len(s.buf)-s.pos {
		s.ensure(n, 1)
	}
	dst := s.buf[s.pos : s.pos+n]
	copy(dst, src)
	s.pos += n
	return unsafe.String(unsafe.SliceData(dst), n)
}

func (s *noscanSlab) allocBytes(src []byte) []byte {
	n := len(src)
	if n == 0 {
		return zeroBytes
	}
	if !s.reusable && n > defaultSlabSize/2 {
		cp := make([]byte, n)
		copy(cp, src)
		return cp
	}
	s.ensure(n, 1)
	dst := s.buf[s.pos : s.pos+n : s.pos+n]
	copy(dst, src)
	s.pos += n
	return dst
}

// Allocate pointer-free numbers in the same aligned storage used for
// primitive list fields. A full slice prevents append from reaching
// another result, including one decoded later into the same slab.
func allocNumbers[T int16 | int32 | int64](s *noscanSlab, n int) []T {
	if n == 0 {
		return []T{}
	}
	width := int(unsafe.Sizeof(T(0)))
	need := n * width
	if !s.reusable && need > defaultSlabSize/2 {
		return make([]T, n)
	}
	s.ensure(need, width)
	ptr := (*T)(unsafe.Pointer(&s.buf[s.pos]))
	s.pos += need
	return unsafe.Slice(ptr, n)
}

// Cache ptrTypeKey -> *decProg so DecodeObject skips reflect.TypeOf(val).Elem() on hot path!
var ptrDecCache = newDecProgCache()

// DecodeObject deserializes buf into val (must be a non-nil pointer).
func DecodeObject(buf []byte, val interface{}) (int, error) {
	ptrKey, data := efaceParts(val)
	if ptrKey == 0 {
		return 0, DecodeError{nil}
	}
	prog, ok := ptrDecCache.getFast(ptrKey)
	if !ok {
		prog, ok = ptrDecCache.get(ptrKey)
	}
	if !ok {
		vt := reflect.TypeOf(val)
		if vt.Kind() != reflect.Pointer {
			return 0, DecodeError{vt}
		}
		if data == nil {
			return 0, DecodeError{vt}
		}
		var err error
		elem := vt.Elem()
		prog, err = resolveDecoder(rtypeKey(elem), elem, opts.GetDefaultOptions())
		if err != nil {
			return 0, err
		}
		prog, _ = ptrDecCache.getOrCompute(ptrKey, func() (*decProg, error) { return prog, nil })
	} else if data == nil {
		return 0, DecodeError{reflect.PointerTo(prog.vt)}
	}

	if prog.canStop && len(buf) > 0 && buf[0] == 0 {
		return 1, nil
	}
	if prog.leaf.pc != 0 && prog.leaf.lenOff == 0 && len(buf) >= prog.leaf.minSize {
		args := [2]unsafe.Pointer{unsafe.Pointer(unsafe.SliceData(buf)), data}
		if vm.Enter(prog.leaf.pc, unsafe.Pointer(&args)) == vm.ExitDone {
			return prog.leaf.minSize, nil
		}
	}

	worker := decWorkers.Get().(*decWorker)
	slab := &worker.slab
	if prog.leaf.lenOff != 0 {
		if n := prog.leaf.try(buf, data, slab); n != 0 {
			decWorkers.Put(worker)
			return n, nil
		}
	}
	n, err := runDecodeVM(prog, buf, data, slab, &worker.ctx, 0, nil)
	worker.releaseLargePage()
	decWorkers.Put(worker)
	runtime.KeepAlive(val)
	runtime.KeepAlive(buf)
	return n, err
}

// commitPtrWrites applies all queued integer PtrWrites using standard Go pointer
// assignments so the Go compiler emits exact GC write barriers for every Go version.
func commitPtrWrites(ctx *vm.DecodeCtx, objs []unsafe.Pointer, slab *noscanSlab, slabBase, bufBase unsafe.Pointer) {
	n := int(ctx.WriteLen)
	if n == 0 {
		return
	}
	writes := ctx.InlineWrites[:n]
	for i := range writes {
		w := writes[i]
		dst := (*unsafe.Pointer)(unsafe.Add(objs[w.ObjIdx], uintptr(w.FieldOff)))
		switch w.SrcFlag & 0xff {
		case vm.SrcArena:
			*dst = unsafe.Add(objs[w.SrcFlag>>8], uintptr(w.SrcOff))
		case vm.SrcSlab:
			*dst = unsafe.Add(slabBase, uintptr(w.SrcOff))
		case vm.SrcBuf:
			*dst = unsafe.Add(bufBase, uintptr(w.SrcOff))
		case vm.SrcNil:
			if *dst != nil {
				*dst = nil
			}
		case vm.SrcZeroSlice:
			*dst = zeroSliceBase
		case vm.SrcStrSlot:
			slot := &slab.strBuf[w.SrcFlag>>8]
			*(*unsafe.Pointer)(unsafe.Pointer(slot)) = unsafe.Add(slabBase, uintptr(w.SrcOff))
			*dst = unsafe.Pointer(slot)
		case vm.SrcStrSlotEmpty:
			slot := &slab.strBuf[w.SrcFlag>>8]
			*(*unsafe.Pointer)(unsafe.Pointer(slot)) = nil
			*dst = unsafe.Pointer(slot)
		}
	}
	ctx.WriteLen = 0
}

func syncStrSlabCtx(ctx *vm.DecodeCtx, slab *noscanSlab) {
	if len(slab.strBuf) > 0 {
		ctx.StrSlabPtr = uintptr(unsafe.Pointer(unsafe.SliceData(slab.strBuf)))
		ctx.StrSlabPos = int64(slab.strPos) * 16
		ctx.StrSlabCap = int64(len(slab.strBuf)) * 16
	} else {
		ctx.StrSlabPtr = 0
		ctx.StrSlabPos = 0
		ctx.StrSlabCap = 0
	}
}

// Batch repeated short string lists only within one decode. Use exactly
// one allocation for the first list and cap the retained backing array at
// four equal-sized lists. A full slice expression isolates append capacity.
type stringListBlock struct {
	rest []string
	last int
}

func (b *stringListBlock) alloc(n int) []string {
	if n > 8 || n != b.last {
		b.last = n
		b.rest = nil
		return make([]string, n)
	}
	if len(b.rest) == 0 {
		b.rest = make([]string, 4*n)
	}
	out := b.rest[:n:n]
	b.rest = b.rest[n:]
	return out
}

// Keep array ownership in Go. Only the mask address crosses the JIT boundary.
func (b *decCtxBuf) resetReqMask(depth, fields int) {
	n := (fields + 63) / 64
	if depth == len(b.reqMasks) {
		b.reqMasks = append(b.reqMasks, nil)
	}
	mask := b.reqMasks[depth]
	if cap(mask) < n {
		mask = make([]uint64, n)
	}
	mask = mask[:n]
	b.reqMasks[depth] = mask
	for i := range mask {
		mask[i] = ^uint64(0)
	}
	mask[n-1] >>= uint(n*64 - fields)
	b.ctx.ReqPtr = uintptr(unsafe.Pointer(unsafe.SliceData(mask)))
}

func runDecode(prog *decProg, buf []byte, root unsafe.Pointer, slab *noscanSlab, cur *decCtxBuf, depth int, stash *reuseStash) (int, error) {
	if prog.canStop && len(buf) > 0 && buf[0] == 0 {
		return 1, nil
	}
	if prog.leaf.pc != 0 {
		if n := prog.leaf.try(buf, root, slab); n > 0 {
			return n, nil
		}
	}
	return runDecodeVM(prog, buf, root, slab, cur, depth, stash)
}

// Bound both the stack array of end offsets and the work before a fallback.
const maxStringRun = 512

// For a reusable decoder a run of short strings can fit in the current
// slab, length words included. Check the entire span before changing dst.
func copyStringRun(src []byte, dst []string, slab *noscanSlab) int {
	if len(src) < 4 || len(dst) > maxStringRun {
		return 0
	}
	width := int(binary.BigEndian.Uint32(src))
	step := width + 4
	available := len(slab.buf) - slab.pos
	if available > math.MaxUint16 {
		available = math.MaxUint16
	}
	if len(src) < available {
		available = len(src)
	}
	n := step * len(dst)
	if n > available {
		return copyVariableRun(src[:available], dst, slab)
	}
	for p := step; p < n; p += step {
		if int(binary.BigEndian.Uint32(src[p:])) != width {
			return copyVariableRun(src[:available], dst, slab)
		}
	}
	if width == 0 {
		for i := range dst {
			dst[i] = ""
		}
		return n
	}
	data := slab.allocString(src[:n])
	p := 0
	for i := range dst {
		dst[i] = data[p+4 : p+step]
		p += step
	}
	return n
}

func copyVariableRun(src []byte, dst []string, slab *noscanSlab) int {
	var ends [maxStringRun]uint16
	pos := 0
	for i := range dst {
		if len(src)-pos < 4 {
			return 0
		}
		pos += 4 + int(binary.BigEndian.Uint32(src[pos:]))
		if pos > len(src) {
			return 0
		}
		ends[i] = uint16(pos)
	}
	data := slab.allocString(src[:pos])
	start := 0
	for i := range dst {
		end := int(ends[i])
		if end == start+4 {
			dst[i] = ""
		} else {
			dst[i] = data[start+4 : end]
		}
		start = end
	}
	return pos
}

func runDecodeVM(prog *decProg, buf []byte, root unsafe.Pointer, slab *noscanSlab, cur *decCtxBuf, depth int, stash *reuseStash) (int, error) {
	if prog.topInit != nil {
		callInitDefault(prog.topInit, root)
	}
	ctx := &cur.ctx
	var bufBase unsafe.Pointer
	if len(buf) > 0 {
		bufBase = unsafe.Pointer(unsafe.SliceData(buf))
		ctx.BufPtr = uintptr(bufBase)
		ctx.BufLen = int64(len(buf))
	} else {
		ctx.BufPtr = 0
		ctx.BufLen = 0
	}

	var inlineObjs [inlineObjsCap]unsafe.Pointer
	inlineObjs[0] = root
	// Reserve stable indices for lazily allocated groups. Keep the Go
	// pointers here, never in the JIT's integer-only context.
	objs := inlineObjs[:1+len(prog.arenaTypes)]
	ctx.ArenaUsed = 0
	for i := range prog.arenaTypes {
		ctx.ArenaBase[i] = 0
	}
	var heapObjs []unsafe.Pointer
	appendObj := func(p unsafe.Pointer) uint32 {
		idx := uint32(len(objs))
		if heapObjs == nil && len(objs) < inlineObjsCap {
			objs = append(objs, p)
			return idx
		}
		if heapObjs == nil {
			if cur.objs != nil && cap(cur.objs) >= inlineObjsCap+1 {
				heapObjs = append(cur.objs[:0], objs...)
			} else {
				heapObjs = make([]unsafe.Pointer, len(objs), inlineObjsCap*2)
				copy(heapObjs, objs)
			}
		}
		heapObjs = append(heapObjs, p)
		objs = heapObjs
		return idx
	}

	slabBase := unsafe.Pointer(unsafe.SliceData(slab.buf))
	ctx.IC = 0
	ctx.WP = uintptr(root)
	ctx.ObjIdx = 0
	ctx.ObjOff = 0
	ctx.ST = 0
	ctx.ResumeOff = 0
	ctx.SlabPtr = uintptr(slabBase)
	ctx.SlabPos = int64(slab.pos)
	ctx.SlabCap = int64(len(slab.buf))
	ctx.WritePtr = 0
	ctx.WriteLen = 0
	// StackPtr == 0 tells JIT to derive InlineStack & InlineWrites directly from CTX (stack-move safe!).
	ctx.WriteCap = vm.InlineWriteCap
	ctx.Tag = 0
	ctx.Arg0 = 0
	ctx.Arg1 = 0
	ctx.Arg2 = 0
	ctx.ErrCode = 0
	ctx.StackPtr = 0
	ctx.StackCap = vm.DecInlineStackCap
	ctx.LoopBudget = vm.DefaultLoopBudget
	syncStrSlabCtx(ctx, slab)

	var dynStack []vm.DecFrame
	var reqDepth int
	var stringLists stringListBlock

	getStackSlice := func() []vm.DecFrame {
		if dynStack != nil {
			return dynStack
		}
		return ctx.InlineStack[:]
	}

	pc := prog.entryPC
	for {
		returned := decodeWord(vm.Enter(pc, unsafe.Pointer(ctx)))
		// Invariant I5: ALWAYS commit pending PtrWrites against the current slabBase/strBuf first!
		if ctx.WriteLen != 0 {
			commitPtrWrites(ctx, objs, slab, slabBase, bufBase)
		}
		slab.pos = int(ctx.SlabPos)
		slab.strPos = int(ctx.StrSlabPos >> 4)

		exit := returned.code()
		var childDst unsafe.Pointer
		var childType reflect.Type
		switch exit {
		case vm.ExitDone:
			ic := int(ctx.IC)
			if heapObjs != nil {
				cur.releaseObjs(heapObjs)
			}
			return ic, nil

		case vm.ExitError:
			ic := int(ctx.IC)
			err := decodeErrFromCtx(prog, ctx)
			if heapObjs != nil {
				cur.releaseObjs(heapObjs)
			}
			return ic, err

		case vm.ExitYield:
			ctx.LoopBudget = vm.DefaultLoopBudget

		case vm.ExitGrowStack:
			newCap := int(ctx.StackCap) * 2
			if newCap > defs.StackSize {
				if int(ctx.StackCap) >= defs.StackSize {
					ic := int(ctx.IC)
					if heapObjs != nil {
						cur.releaseObjs(heapObjs)
					}
					return ic, fmt.Errorf("frugal: decoder stack overflow")
				}
				newCap = defs.StackSize
			}
			ns := make([]vm.DecFrame, newCap)
			copy(ns, getStackSlice()[:ctx.ST])
			dynStack = ns
			ctx.StackPtr = uintptr(unsafe.Pointer(&dynStack[0]))
			ctx.StackCap = int64(len(dynStack))

		case vm.ExitFlushSlab:
			need := int(ctx.Arg0)
			align := int(ctx.Arg1)
			if need > 0 {
				slab.ensure(need, align)
				slabBase = unsafe.Pointer(unsafe.SliceData(slab.buf))
				ctx.SlabPtr = uintptr(slabBase)
				ctx.SlabPos = int64(slab.pos)
				ctx.SlabCap = int64(len(slab.buf))
			}

		case vm.ExitFlushStrSlab:
			sz := defaultStrSlabLen
			if slab.reusable && len(slab.strBuf) > 0 {
				sz = len(slab.strBuf) * 2
				if sz > 1<<20 {
					sz = 1 << 20
				}
			}
			slab.strBuf = make([]string, sz)
			slab.strPos = 0
			syncStrSlabCtx(ctx, slab)

		case vm.ExitAllocLargeStr:
			n := int(ctx.Arg0)
			kind := ctx.Arg1 // 0=string, 1=[]byte, 2=*string
			src := buf[ctx.IC+4 : ctx.IC+4+int64(n)]
			dst := unsafe.Add(objs[ctx.ObjIdx], uintptr(ctx.ObjOff))
			if slab.reusable {
				slab.ensure(n, 1)
				slabBase = unsafe.Pointer(unsafe.SliceData(slab.buf))
				p := unsafe.Add(slabBase, uintptr(slab.pos))
				copy(slab.buf[slab.pos:slab.pos+n], src)
				slab.pos += n
				ctx.SlabPtr = uintptr(slabBase)
				ctx.SlabPos = int64(slab.pos)
				ctx.SlabCap = int64(len(slab.buf))
				switch kind {
				case 0:
					*(*string)(dst) = unsafe.String((*byte)(p), n)
				case 1:
					*(*[]byte)(dst) = unsafe.Slice((*byte)(p), n)
				case 2:
					slot := (*string)(slab.allocStrSlot())
					*slot = unsafe.String((*byte)(p), n)
					*(*unsafe.Pointer)(dst) = unsafe.Pointer(slot)
					syncStrSlabCtx(ctx, slab)
				}
			} else {
				cp := make([]byte, n)
				copy(cp, src)
				switch kind {
				case 0:
					*(*string)(dst) = unsafe.String(unsafe.SliceData(cp), n)
				case 1:
					*(*[]byte)(dst) = cp
				case 2:
					// A pointer into strBuf keeps every slot alive, including
					// slots filled by later decodes. Keep large payloads out
					// of that shared array in the owning decoder.
					slot := new(string)
					*slot = unsafe.String(unsafe.SliceData(cp), n)
					*(*unsafe.Pointer)(dst) = unsafe.Pointer(slot)
				}
			}
			ctx.IC += 4 + int64(n)

		case vm.ExitDerefAlloc:
			dd := &prog.derefTypes[returned.descriptor(ctx)]
			dst := (*unsafe.Pointer)(unsafe.Add(objs[ctx.ObjIdx], uintptr(ctx.ObjOff)))
			p := *dst
			if p == nil {
				switch dd.kind {
				case derefString:
					p = slab.allocStrSlot()
					syncStrSlabCtx(ctx, slab)
				case derefBinary:
					p = unsafe.Pointer(new([]byte))
				default:
					if stash != nil {
						p = stash.popStruct(dd.rtKey)
					}
					if p == nil {
						if dd.inArena {
							id, bit := dd.arenaID, dd.arenaBit
							if ctx.ArenaUsed&bit == 0 {
								if objs[id+1] == nil {
									objs[id+1] = reflect.New(prog.arenaTypes[id]).UnsafePointer()
									if stash == nil {
										ctx.ArenaBase[id] = uintptr(objs[id+1])
									}
								}
								ctx.ArenaUsed |= bit
								p = unsafe.Add(objs[id+1], dd.arenaOff)
							} else {
								p = reflect.New(dd.rt).UnsafePointer()
							}
						} else {
							p = reflect.New(dd.rt).UnsafePointer()
						}
					}
				}
				*dst = p // Go compiler emits exact GC write barrier!
			}
			if !dd.deferred {
				ctx.ObjIdx = appendObj(p)
				ctx.WP = uintptr(p)
				ctx.ObjOff = 0
				break // resume directly, without decoding a deferred child
			}
			childDst, childType = p, dd.rt
			fallthrough
		case vm.ExitDecodeDefer:
			if exit == vm.ExitDecodeDefer {
				childDst = unsafe.Add(objs[ctx.ObjIdx], uintptr(ctx.ObjOff))
				childType = prog.defers[returned.descriptor(ctx)]
			}
			child, err := resolveDecoder(rtypeKey(childType), childType, prog.opts)
			if err != nil {
				ic := int(ctx.IC)
				if heapObjs != nil {
					cur.releaseObjs(heapObjs)
				}
				return ic, err
			}
			consumed, err := runDecode(child, buf[ctx.IC:], childDst, slab, cur.getChild(depth), depth+1, stash)
			if err != nil {
				ic := int(ctx.IC)
				if heapObjs != nil {
					cur.releaseObjs(heapObjs)
				}
				return ic + consumed, err
			}
			ctx.IC += int64(consumed)
			slabBase = unsafe.Pointer(unsafe.SliceData(slab.buf))
			ctx.SlabPtr = uintptr(slabBase)
			ctx.SlabPos = int64(slab.pos)
			ctx.SlabCap = int64(len(slab.buf))
			syncStrSlabCtx(ctx, slab)

		case vm.ExitAllocSlice:
			sd := &prog.slices[returned.descriptor(ctx)]
			cnt := int(ctx.Arg1)
			rem := len(buf) - int(ctx.IC)
			if cnt < 0 || cnt > rem {
				ic := int(ctx.IC)
				if heapObjs != nil {
					cur.releaseObjs(heapObjs)
				}
				return ic, fmt.Errorf("frugal: declared list size %d exceeds remaining buffer %d", cnt, rem)
			}
			dst := unsafe.Add(objs[ctx.ObjIdx], uintptr(ctx.ObjOff))
			stk := getStackSlice()
			top := &stk[ctx.ST-1]
			if cnt == 0 {
				// Non-nil empty slice with zero heap allocations.
				sh := (*sliceHeader)(dst)
				sh.data = zeroSliceBase
				sh.len = 0
				sh.cap = 0
				top.Counter = 0
			} else {
				var elemBase unsafe.Pointer
				decodedInGo := false
				switch sd.kind {
				case sliceAllocMap:
					end, err := decodeMapList(sd.mapElem, buf, int(ctx.IC), cnt, dst, slab, cur, depth, stash)
					if err != nil {
						if heapObjs != nil {
							cur.releaseObjs(heapObjs)
						}
						return end, err
					}
					ctx.IC = int64(end)
					slabBase = unsafe.Pointer(unsafe.SliceData(slab.buf))
					ctx.SlabPtr = uintptr(slabBase)
					ctx.SlabPos = int64(slab.pos)
					ctx.SlabCap = int64(len(slab.buf))
					syncStrSlabCtx(ctx, slab)
					decodedInGo = true
				case sliceAllocString:
					var capN int
					if stash != nil {
						elemBase, capN = stash.popSlice(stringElemKey, cnt)
					}
					if elemBase == nil {
						var s []string
						if stash == nil {
							s = stringLists.alloc(cnt)
						} else {
							s = make([]string, cnt)
						}
						elemBase = unsafe.Pointer(unsafe.SliceData(s))
						capN = cap(s)
					}
					sh := (*sliceHeader)(dst)
					sh.data = elemBase
					sh.len = cnt
					sh.cap = capN
					// A miss leaves the cursor and dst untouched for dStr.
					var used int
					if cnt == 3 {
						used = tryStringTriple(buf[ctx.IC:], unsafe.Slice((*string)(elemBase), cnt), slab)
					} else if slab.reusable && cnt >= 16 {
						used = copyStringRun(buf[ctx.IC:], unsafe.Slice((*string)(elemBase), cnt), slab)
					}
					if used != 0 {
						ctx.IC += int64(used)
						ctx.SlabPos = int64(slab.pos)
						top.Counter = 0
						decodedInGo = true
					}
				case sliceAllocBinary:
					var capN int
					if stash != nil {
						elemBase, capN = stash.popSlice(bytesElemKey, cnt)
					}
					if elemBase == nil {
						s := make([][]byte, cnt)
						elemBase = unsafe.Pointer(unsafe.SliceData(s))
						capN = cnt
					}
					sh := (*sliceHeader)(dst)
					sh.data = elemBase
					sh.len = cnt
					sh.cap = capN
				case sliceAllocPtrStruct:
					if stash != nil && stash.hasStruct(sd.backingElemKey) {
						elemProg, err := sd.resolveElemProg(prog.opts)
						if err != nil {
							ic := int(ctx.IC)
							if heapObjs != nil {
								cur.releaseObjs(heapObjs)
							}
							return ic, err
						}
						ptrsData, ptrsCap := stash.popSlice(sd.elemKey, cnt)
						if ptrsData == nil {
							ptrs := make([]unsafe.Pointer, cnt)
							ptrsData = unsafe.Pointer(unsafe.SliceData(ptrs))
							ptrsCap = cnt
						}
						ptrsSlice := unsafe.Slice((*unsafe.Pointer)(ptrsData), cnt)
						var remBase unsafe.Pointer
						var remIdx int
						childCtx := cur.getChild(depth)
						for i := 0; i < cnt; i++ {
							ep := stash.popStruct(sd.backingElemKey)
							if ep == nil {
								if remBase == nil {
									remBase = sd.backing.alloc(cnt - i)
									remIdx = 0
								}
								ep = unsafe.Add(remBase, uintptr(remIdx)*sd.elemSize)
								remIdx++
							}
							consumed, err := runDecode(elemProg, buf[ctx.IC:], ep, slab, childCtx, depth+1, stash)
							if err != nil {
								ic := int(ctx.IC)
								if heapObjs != nil {
									cur.releaseObjs(heapObjs)
								}
								return ic + consumed, err
							}
							ctx.IC += int64(consumed)
							ptrsSlice[i] = ep
						}
						sh := (*sliceHeader)(dst)
						sh.data = ptrsData
						sh.len = cnt
						sh.cap = ptrsCap
						slabBase = unsafe.Pointer(unsafe.SliceData(slab.buf))
						ctx.SlabPtr = uintptr(slabBase)
						ctx.SlabPos = int64(slab.pos)
						ctx.SlabCap = int64(len(slab.buf))
						syncStrSlabCtx(ctx, slab)
						top.Counter = 0
						decodedInGo = true
					} else {
						// Batch-allocate ONE contiguous backing array (1..8 via cached ArrayOf, >8 via MakeSlice)
						// plus native []unsafe.Pointer (GC-identical to []*SubStruct: 0 garbage SliceHeader).
						backingPtr := sd.backing.alloc(cnt)
						var ptrsData unsafe.Pointer
						var ptrsCap int
						if stash != nil {
							ptrsData, ptrsCap = stash.popSlice(sd.elemKey, cnt)
						}
						if ptrsData == nil {
							ptrs := make([]unsafe.Pointer, cnt)
							ptrsData = unsafe.Pointer(unsafe.SliceData(ptrs))
							ptrsCap = cnt
						}
						ptrsSlice := unsafe.Slice((*unsafe.Pointer)(ptrsData), cnt)
						for i := 0; i < cnt; i++ {
							ptrsSlice[i] = unsafe.Add(backingPtr, uintptr(i)*sd.elemSize)
						}
						sh := (*sliceHeader)(dst)
						sh.data = ptrsData
						sh.len = cnt
						sh.cap = ptrsCap
						elemBase = backingPtr
					}
				default:
					var capN int
					if stash != nil {
						elemBase, capN = stash.popSlice(sd.elemKey, cnt)
					}
					if elemBase == nil {
						elemBase = sd.backing.alloc(cnt)
						capN = cnt
					}
					sh := (*sliceHeader)(dst)
					sh.data = elemBase
					sh.len = cnt
					sh.cap = capN
				}
				if !decodedInGo {
					idx := appendObj(elemBase)
					ctx.WP = uintptr(elemBase)
					ctx.ObjIdx = idx
					ctx.ObjOff = 0
					top.Counter = uint64(cnt)
				}
			}

		case vm.ExitDecodeMap:
			md := prog.maps[returned.descriptor(ctx)]
			dst := unsafe.Add(objs[ctx.ObjIdx], uintptr(ctx.ObjOff))
			if md.fast == mapFastStrStr {
				if m, n := tryStringMapPair(buf[ctx.IC:], slab, stash, md.rtKey); n != 0 {
					*(*map[string]string)(dst) = m
					ctx.IC += int64(n)
					ctx.SlabPos = int64(slab.pos)
					// Both the packed and context exits resume below.
					break
				}
			}
			raw, newIC, err := decodeMap(md, buf, int(ctx.IC), slab, cur, depth, stash)
			if err != nil {
				if heapObjs != nil {
					cur.releaseObjs(heapObjs)
				}
				return newIC, err
			}
			*(*unsafe.Pointer)(dst) = raw
			ctx.IC = int64(newIC)
			// Sync slab in case decodeMap advanced/refilled it.
			slabBase = unsafe.Pointer(unsafe.SliceData(slab.buf))
			ctx.SlabPtr = uintptr(slabBase)
			ctx.SlabPos = int64(slab.pos)
			ctx.SlabCap = int64(len(slab.buf))
			syncStrSlabCtx(ctx, slab)

		case vm.ExitSkipField:
			newIC, err := skipValue(buf, int(ctx.IC), defs.Tag(ctx.Tag))
			if err != nil {
				if heapObjs != nil {
					cur.releaseObjs(heapObjs)
				}
				return newIC, err
			}
			ctx.IC = int64(newIC)

		case vm.ExitSkipStruct:
			newIC, err := skipValue(buf, int(ctx.IC), defs.T_struct)
			if err != nil {
				if heapObjs != nil {
					cur.releaseObjs(heapObjs)
				}
				return newIC, err
			}
			ctx.IC = int64(newIC)

		case vm.ExitInitDefault:
			dst := unsafe.Add(objs[ctx.ObjIdx], uintptr(ctx.ObjOff))
			callInitDefault(prog.initFns[returned.descriptor(ctx)], dst)

		case vm.ExitReqBitmapInit:
			cur.resetReqMask(reqDepth, len(prog.reqs[returned.descriptor(ctx)].reqIDs))
			reqDepth++
		case vm.ExitReqBitmapChk:
			reqDepth--
			for i, word := range cur.reqMasks[reqDepth] {
				if word != 0 {
					if heapObjs != nil {
						cur.releaseObjs(heapObjs)
					}
					rd := &prog.reqs[returned.descriptor(ctx)]
					id := rd.reqIDs[i*64+bits.TrailingZeros64(word)]
					return int(ctx.IC), fmt.Errorf("frugal: missing required field %d for type %s", id, rd.structType)
				}
			}
			ctx.ReqPtr = 0
			if reqDepth > 0 {
				ctx.ReqPtr = uintptr(unsafe.Pointer(unsafe.SliceData(cur.reqMasks[reqDepth-1])))
			}

		default:
			panic(fmt.Sprintf("frugal: unknown decoder VM exit %d", exit))
		}
		// Only a successful, nonterminal exit reaches the resume label.
		pc = prog.entryPC + returned.resume(ctx)
	}
}

func decodeErrFromCtx(prog *decProg, ctx *vm.DecodeCtx) error {
	switch ctx.ErrCode {
	case vm.ErrEOF:
		return fmt.Errorf("frugal: unexpected EOF at offset %d", ctx.IC)
	case vm.ErrTypeMismatch:
		return fmt.Errorf("frugal: type mismatch, %d expected, got %d", defs.Tag(ctx.Arg0), ctx.Arg1)
	case vm.ErrOversizedAlloc:
		return fmt.Errorf("frugal: invalid or oversized length at offset %d", ctx.IC)
	case vm.ErrMissingRequired:
		rd := &prog.reqs[ctx.Arg0]
		remMask := uint64(ctx.Arg1)
		bit := int(ctx.Arg2)*64 + bits.TrailingZeros64(remMask)
		fid := uint16(0)
		if bit < len(rd.reqIDs) {
			fid = rd.reqIDs[bit]
		}
		return fmt.Errorf("frugal: missing required field %d for type %s", fid, rd.structType)
	default:
		return fmt.Errorf("frugal: decoder error %d at offset %d", ctx.ErrCode, ctx.IC)
	}
}

// --- SwissMap-Native Map Decoding (zero go:linkname) ---

// shortStringEnds validates three length-prefixed strings without changing
// the destination or allocation cursor. Offsets exclude all length words.
// The caller reserves room for the exact number of words in the run and
// bounds payloads by half a slab. This also rejects negative wire lengths.
func shortStringEnds(src []byte, limit int) (int, int, int) {
	a := int(binary.BigEndian.Uint32(src))
	if a == 0 || a > limit {
		return 0, 0, 0
	}
	b := a + int(binary.BigEndian.Uint32(src[4+a:]))
	if b == a || b > limit {
		return 0, 0, 0
	}
	c := b + int(binary.BigEndian.Uint32(src[8+b:]))
	if c == b || c > limit {
		return 0, 0, 0
	}
	return a, b, c
}

// Finish a three-string list in the allocation exit, without adding the
// backing array to the VM roots or queuing a pointer write per string.
func tryStringTriple(src []byte, dst []string, s *noscanSlab) int {
	const words = 3 * 4
	if len(src) < words {
		return 0
	}
	limit := len(src) - words
	if limit > defaultSlabSize/2 {
		limit = defaultSlabSize / 2
	}
	a, b, c := shortStringEnds(src, limit)
	if c == 0 || c > len(s.buf)-s.pos {
		return 0
	}
	out := s.buf[s.pos : s.pos+c]
	s.pos += c
	copy(out[:a], src[4:4+a])
	copy(out[a:b], src[8+a:8+b])
	copy(out[b:], src[12+b:12+c])
	text := unsafe.String(unsafe.SliceData(out), c)
	dst[0], dst[1], dst[2] = text[:a], text[a:b], text[b:]
	return words + c
}

// Check both entries before consuming any slab space or popping a map.
// Leave every miss to decodeMap for the original error and partial result.
func tryStringMapPair(src []byte, s *noscanSlab, stash *reuseStash, key uintptr) (map[string]string, int) {
	const header = 6
	const overhead = header + 4*4
	if len(src) < overhead || src[0] != byte(defs.T_string) || src[1] != byte(defs.T_string) || binary.BigEndian.Uint32(src[2:]) != 2 {
		return nil, 0
	}
	payload := src[header:]
	limit := len(src) - overhead
	if limit > defaultSlabSize/2 {
		limit = defaultSlabSize / 2
	}
	a, b, c := shortStringEnds(payload, limit)
	if c == 0 {
		return nil, 0
	}
	n := c + int(binary.BigEndian.Uint32(payload[12+c:]))
	if n == c || n > limit || n > len(s.buf)-s.pos {
		return nil, 0
	}
	out := s.buf[s.pos : s.pos+n]
	s.pos += n
	copy(out[:a], payload[4:4+a])
	copy(out[a:b], payload[8+a:8+b])
	copy(out[b:c], payload[12+b:12+c])
	copy(out[c:], payload[16+c:16+n])
	text := unsafe.String(unsafe.SliceData(out), n)
	m := reuseOrMakeMap[string, string](stash, key, 2)
	// Insert in wire order so the last value wins for duplicate keys.
	m[text[:a]] = text[a:b]
	m[text[b:c]] = text[c:]
	return m, overhead + n
}

// Decode adjacent key/value strings together when both fit in the
// current slab. Leave a miss to readStr for large values and exact errors.
func tryStringEntry(src []byte, s *noscanSlab) (string, string, int) {
	if len(src) < 8 {
		return "", "", 0
	}
	n := int(binary.BigEndian.Uint32(src))
	if n == 0 || n > defaultSlabSize/2 || n > len(src)-8 {
		return "", "", 0
	}
	m := int(binary.BigEndian.Uint32(src[4+n:]))
	size := n + m
	if m == 0 || size > defaultSlabSize/2 || size > len(src)-8 || size > len(s.buf)-s.pos {
		return "", "", 0
	}
	out := s.buf[s.pos : s.pos+size]
	copy(out[:n], src[4:4+n])
	copy(out[n:], src[8+n:8+size])
	s.pos += size
	owned := unsafe.String(unsafe.SliceData(out), size)
	return owned[:n], owned[n:], 8 + size
}

func readStr(buf []byte, pos int, slab *noscanSlab) (string, int, error) {
	if pos+4 > len(buf) {
		return "", pos, fmt.Errorf("frugal: unexpected EOF reading string length")
	}
	ln := int(int32(binary.BigEndian.Uint32(buf[pos:])))
	pos += 4
	if ln < 0 || pos+ln > len(buf) {
		return "", pos, fmt.Errorf("frugal: invalid string length %d", ln)
	}
	return slab.allocString(buf[pos : pos+ln]), pos + ln, nil
}

func readBin(buf []byte, pos int, slab *noscanSlab) ([]byte, int, error) {
	if pos+4 > len(buf) {
		return nil, pos, fmt.Errorf("frugal: unexpected EOF reading binary length")
	}
	ln := int(int32(binary.BigEndian.Uint32(buf[pos:])))
	pos += 4
	if ln < 0 || pos+ln > len(buf) {
		return nil, pos, fmt.Errorf("frugal: invalid binary length %d", ln)
	}
	return slab.allocBytes(buf[pos : pos+ln]), pos + ln, nil
}

func reuseOrMakeMap[K comparable, V any](stash *reuseStash, rtKey uintptr, cnt int) map[K]V {
	if stash != nil {
		if raw := stash.popMap(rtKey); raw != nil {
			return *(*map[K]V)(unsafe.Pointer(&raw))
		}
	}
	// Small maps need no capacity hint. Let the compiler use the
	// runtime's small-map constructor instead of the general allocator.
	if cnt <= 8 {
		return make(map[K]V)
	}
	return make(map[K]V, cnt)
}

func readStrSlice(buf []byte, pos int, slab *noscanSlab, stash *reuseStash) ([]string, int, error) {
	if pos+5 > len(buf) {
		return nil, pos, fmt.Errorf("frugal: unexpected EOF decoding string list header")
	}
	et := defs.Tag(buf[pos])
	cnt := int(int32(binary.BigEndian.Uint32(buf[pos+1:])))
	pos += 5
	if cnt < 0 {
		return nil, pos, fmt.Errorf("frugal: negative list length %d", cnt)
	}
	if et != defs.T_string {
		for i := 0; i < cnt; i++ {
			var err error
			pos, err = skipValue(buf, pos, et)
			if err != nil {
				return nil, pos, err
			}
		}
		return nil, pos, nil
	}
	if cnt == 0 {
		return emptyStrSlice, pos, nil
	}
	if cnt > (len(buf)-pos)/4 {
		return nil, pos, fmt.Errorf("frugal: list length %d exceeds remaining wire bytes", cnt)
	}
	var s []string
	if stash != nil {
		if data, c := stash.popSlice(stringElemKey, cnt); data != nil {
			s = unsafe.Slice((*string)(data), c)[:cnt]
		}
	}
	if s == nil {
		s = make([]string, cnt)
	}
	for i := 0; i < cnt; i++ {
		str, p2, err := readStr(buf, pos, slab)
		if err != nil {
			return nil, p2, err
		}
		s[i] = str
		pos = p2
	}
	return s, pos, nil
}

func readI64Slice(buf []byte, pos int, slab *noscanSlab) ([]int64, int, error) {
	if pos+5 > len(buf) {
		return nil, pos, fmt.Errorf("frugal: unexpected EOF decoding i64 list header")
	}
	et := defs.Tag(buf[pos])
	cnt := int(int32(binary.BigEndian.Uint32(buf[pos+1:])))
	pos += 5
	if cnt < 0 {
		return nil, pos, fmt.Errorf("frugal: negative list length %d", cnt)
	}
	if et != defs.T_i64 {
		for i := 0; i < cnt; i++ {
			var err error
			pos, err = skipValue(buf, pos, et)
			if err != nil {
				return nil, pos, err
			}
		}
		return nil, pos, nil
	}
	if cnt == 0 {
		return emptyI64Slice, pos, nil
	}
	if cnt > (len(buf)-pos)/8 {
		return nil, pos, fmt.Errorf("frugal: list length %d exceeds remaining wire bytes", cnt)
	}
	s := allocNumbers[int64](slab, cnt)
	for i := 0; i < cnt; i++ {
		s[i] = int64(binary.BigEndian.Uint64(buf[pos:]))
		pos += 8
	}
	return s, pos, nil
}

func readI32Slice(buf []byte, pos int, slab *noscanSlab) ([]int32, int, error) {
	if pos+5 > len(buf) {
		return nil, pos, fmt.Errorf("frugal: unexpected EOF decoding i32 list header")
	}
	et := defs.Tag(buf[pos])
	cnt := int(int32(binary.BigEndian.Uint32(buf[pos+1:])))
	pos += 5
	if cnt < 0 {
		return nil, pos, fmt.Errorf("frugal: negative list length %d", cnt)
	}
	if et != defs.T_i32 {
		for i := 0; i < cnt; i++ {
			var err error
			pos, err = skipValue(buf, pos, et)
			if err != nil {
				return nil, pos, err
			}
		}
		return nil, pos, nil
	}
	if cnt == 0 {
		return emptyI32Slice, pos, nil
	}
	if cnt > (len(buf)-pos)/4 {
		return nil, pos, fmt.Errorf("frugal: list length %d exceeds remaining wire bytes", cnt)
	}
	s := allocNumbers[int32](slab, cnt)
	for i := 0; i < cnt; i++ {
		s[i] = int32(binary.BigEndian.Uint32(buf[pos:]))
		pos += 4
	}
	return s, pos, nil
}

// Each block is private to one map and contains at most four children.
// Only the typed object backing is shared. Keep independently mutable
// pointer slices separate, so storing a new pointer in one cannot pin
// it through a different slice after that map entry is discarded.
type mapChildBlock struct {
	base unsafe.Pointer
	used int
}

func (b *mapChildBlock) alloc(md *mapDesc, n, remaining int, stride uintptr) unsafe.Pointer {
	if n > 2 || stride > 256 || stride == 0 {
		return md.vBacking.alloc(n)
	}
	if b.base == nil || b.used+n > 4 {
		if remaining == 1 {
			return md.vBacking.alloc(n)
		}
		b.base = md.vBacking.alloc(4)
		b.used = 0
	}
	ptr := unsafe.Add(b.base, uintptr(b.used)*stride)
	b.used += n
	return ptr
}

// The caller has checked the struct tag and the positive list count.
// Decode new objects from the payload without checking the reuse stash
// for every entry. Each row owns a separate backing allocation.
func readFreshRow(backing *smallArrCache, prog *decProg, count int, buf []byte, pos int, slab *noscanSlab, child *decCtxBuf, depth int, stride uintptr) ([]unsafe.Pointer, int, error) {
	out := make([]unsafe.Pointer, count)
	base := backing.alloc(count)
	for i := range out {
		ep := unsafe.Add(base, uintptr(i)*stride)
		n, err := runDecode(prog, buf[pos:], ep, slab, child, depth+1, nil)
		if err != nil {
			return nil, pos + n, err
		}
		pos += n
		out[i] = ep
	}
	return out, pos, nil
}

func readPtrStructSlice(md *mapDesc, vProg *decProg, block *mapChildBlock, remaining int, buf []byte, pos int, slab *noscanSlab, child *decCtxBuf, depth int, stash *reuseStash) ([]unsafe.Pointer, int, error) {
	if pos+5 > len(buf) {
		return nil, pos, fmt.Errorf("frugal: unexpected EOF decoding struct list header")
	}
	et := defs.Tag(buf[pos])
	if et != defs.T_struct {
		return nil, pos, fmt.Errorf("frugal: type mismatch, %d expected, got %d", defs.T_struct, et)
	}
	cnt := int(int32(binary.BigEndian.Uint32(buf[pos+1:])))
	pos += 5
	if cnt < 0 || cnt > len(buf)-pos {
		return nil, pos, fmt.Errorf("frugal: declared list size %d exceeds remaining buffer %d", cnt, len(buf)-pos)
	}
	if cnt == 0 {
		return emptyPtrSlice, pos, nil
	}
	var ptrs []unsafe.Pointer
	borrowed := false
	if stash != nil {
		key := md.vListElemKey
		if stash.leafRows {
			key = md.rtKey
		}
		if data, capN := stash.popSlice(key, cnt); data != nil {
			ptrs = unsafe.Slice((*unsafe.Pointer)(data), capN)
			borrowed = stash.leafRows
			if borrowed {
				clearSlice(ptrs[cnt:])
			}
			ptrs = ptrs[:cnt]
		}
	}
	if ptrs == nil {
		if stash != nil && stash.leafRows {
			// A leaf-only root has no separate bucket of child objects.
			// After a row miss every child must be decoded afresh.
			return readFreshRow(md.vBacking, vProg, cnt, buf, pos, slab, child, depth, md.v.V.V.S.Size())
		}
		ptrs = make([]unsafe.Pointer, cnt)
	}
	var base unsafe.Pointer
	var idx int
	stride := md.v.V.V.S.Size()
	for i := 0; i < cnt; i++ {
		var ep unsafe.Pointer
		if borrowed {
			ep = ptrs[i]
			if ep != nil {
				// A complete leaf checks all headers and STOP before
				// writing. Sparse, reordered or truncated frames must
				// start from a zero object, as must Go-only fields.
				if vProg.leaf.fillsStruct {
					if n := vProg.leaf.try(buf[pos:], ep, slab); n != 0 {
						pos += n
						continue
					}
				}
				reflect.NewAt(vProg.vt, ep).Elem().SetZero()
			}
		} else if stash != nil {
			ep = stash.popStruct(md.vStructKey)
		}
		if ep == nil {
			if base == nil {
				if stash == nil && block != nil {
					base = block.alloc(md, cnt, remaining, stride)
				} else {
					base = md.vBacking.alloc(cnt - i)
				}
				idx = 0
			}
			ep = unsafe.Add(base, uintptr(idx)*stride)
			idx++
		}
		consumed, err := runDecode(vProg, buf[pos:], ep, slab, child, depth+1, stash)
		if err != nil {
			return nil, pos + consumed, err
		}
		pos += consumed
		ptrs[i] = ep
	}
	return ptrs, pos, nil
}

func (md *mapDesc) resolveDecProg(isKey bool) (*decProg, error) {
	var slot *atomic.Pointer[decProg]
	var t *defs.Type
	if isKey {
		slot = &md.kDecProg
		t = md.k
	} else {
		slot = &md.vDecProg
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
	p, err := resolveDecoder(rtypeKey(st), st, md.opts)
	if err != nil {
		return nil, err
	}
	slot.Store(p)
	return p, nil
}

// The caller checks the element tag, length and remaining bytes. Publish
// the slice before filling it, so truncated frames retain the decoded prefix.
func decodeMapList(md *mapDesc, buf []byte, pos, count int, dst unsafe.Pointer, slab *noscanSlab, cur *decCtxBuf, depth int, stash *reuseStash) (int, error) {
	if stash == nil {
		switch md.fast {
		case mapFastI16I16:
			return decodeIntMaps[int16](md, buf, pos, count, dst)
		case mapFastI32I32:
			return decodeIntMaps[int32](md, buf, pos, count, dst)
		case mapFastI64I64:
			if !md.kIsEnum && !md.vIsEnum {
				return decodeIntMaps[int64](md, buf, pos, count, dst)
			}
		}
	}
	var items []unsafe.Pointer
	if stash != nil {
		if base, capacity := stash.popSlice(md.rtKey, count); base != nil {
			items = unsafe.Slice((*unsafe.Pointer)(base), capacity)[:count]
		}
	}
	if items == nil {
		items = make([]unsafe.Pointer, count)
	}
	*(*[]unsafe.Pointer)(dst) = items
	for i := range items {
		if md.fast == mapFastStrStr {
			if m, n := tryStringMapPair(buf[pos:], slab, stash, md.rtKey); n != 0 {
				items[i] = *(*unsafe.Pointer)(unsafe.Pointer(&m))
				pos += n
				continue
			}
		}
		raw, end, err := decodeMap(md, buf, pos, slab, cur, depth, stash)
		if err != nil {
			return end, err
		}
		items[i] = raw
		pos = end
	}
	return pos, nil
}

// Decode a sequence of fixed-width integer maps without dispatching through
// decodeElem and decodeMap for every entry. Each map belongs to the caller.
// ReusableDecoder goes through the normal stash-aware path.
func decodeIntMaps[T int16 | int32 | int64](md *mapDesc, buf []byte, pos, count int, dst unsafe.Pointer) (int, error) {
	items := make([]map[T]T, count)
	*(*[]map[T]T)(dst) = items
	for i := range items {
		n, start, err := readMapHeader(md, buf, pos)
		if err != nil {
			return start, err
		}
		pos = start
		var m map[T]T
		if n <= 8 {
			m = make(map[T]T)
		} else {
			m = make(map[T]T, n)
		}
		for j := 0; j < n; j++ {
			switch unsafe.Sizeof(T(0)) {
			case 2:
				m[T(binary.BigEndian.Uint16(buf[pos:]))] = T(binary.BigEndian.Uint16(buf[pos+2:]))
				pos += 4
			case 4:
				m[T(binary.BigEndian.Uint32(buf[pos:]))] = T(binary.BigEndian.Uint32(buf[pos+4:]))
				pos += 8
			case 8:
				m[T(binary.BigEndian.Uint64(buf[pos:]))] = T(binary.BigEndian.Uint64(buf[pos+8:]))
				pos += 16
			}
		}
		items[i] = m
	}
	return pos, nil
}

func readMapHeader(md *mapDesc, buf []byte, pos int) (int, int, error) {
	if pos+6 > len(buf) {
		return 0, pos, fmt.Errorf("frugal: unexpected EOF reading map header")
	}
	kt := defs.Tag(buf[pos])
	vt := defs.Tag(buf[pos+1])
	if kt != md.kTag {
		return 0, pos, fmt.Errorf("frugal: map key type mismatch, expected %d got %d", md.kTag, kt)
	}
	if vt != md.vTag {
		return 0, pos, fmt.Errorf("frugal: map value type mismatch, expected %d got %d", md.vTag, vt)
	}
	cnt := int(int32(binary.BigEndian.Uint32(buf[pos+2:])))
	pos += 6
	if cnt < 0 {
		return 0, pos, fmt.Errorf("frugal: negative map length %d", cnt)
	}
	minPair := 2
	if md.kFixed > 0 && md.vFixed > 0 {
		minPair = md.kFixed + md.vFixed
	}
	if cnt > (len(buf)-pos)/minPair {
		return 0, pos, fmt.Errorf("frugal: declared map size %d exceeds remaining buffer %d", cnt, len(buf)-pos)
	}
	return cnt, pos, nil
}

func decodeMap(md *mapDesc, buf []byte, pos int, slab *noscanSlab, cur *decCtxBuf, depth int, stash *reuseStash) (unsafe.Pointer, int, error) {
	cnt, pos, headerErr := readMapHeader(md, buf, pos)
	if headerErr != nil {
		return nil, pos, headerErr
	}

	// Fast monomorphic SwissMap-native paths!
	switch md.fast {
	case mapFastStrStr:
		m := reuseOrMakeMap[string, string](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			if k, v, used := tryStringEntry(buf[pos:], slab); used != 0 {
				m[k] = v
				pos += used
				continue
			}
			k, p2, err := readStr(buf, pos, slab)
			if err != nil {
				return nil, p2, err
			}
			v, p3, err := readStr(buf, p2, slab)
			if err != nil {
				return nil, p3, err
			}
			m[k] = v
			pos = p3
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastStrI64:
		m := reuseOrMakeMap[string, int64](stash, md.rtKey, cnt)
		if md.vIsEnum {
			for i := 0; i < cnt; i++ {
				k, p2, err := readStr(buf, pos, slab)
				if err != nil {
					return nil, p2, err
				}
				if p2+4 > len(buf) {
					return nil, p2, fmt.Errorf("frugal: unexpected EOF in map<string:enum>")
				}
				m[k] = int64(int32(binary.BigEndian.Uint32(buf[p2:])))
				pos = p2 + 4
			}
		} else {
			for i := 0; i < cnt; i++ {
				k, p2, err := readStr(buf, pos, slab)
				if err != nil {
					return nil, p2, err
				}
				if p2+8 > len(buf) {
					return nil, p2, fmt.Errorf("frugal: unexpected EOF in map<string:i64>")
				}
				m[k] = int64(binary.BigEndian.Uint64(buf[p2:]))
				pos = p2 + 8
			}
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastStrI32:
		m := reuseOrMakeMap[string, int32](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k, p2, err := readStr(buf, pos, slab)
			if err != nil {
				return nil, p2, err
			}
			if p2+4 > len(buf) {
				return nil, p2, fmt.Errorf("frugal: unexpected EOF in map<string:i32>")
			}
			m[k] = int32(binary.BigEndian.Uint32(buf[p2:]))
			pos = p2 + 4
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastStrBool:
		m := reuseOrMakeMap[string, bool](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k, p2, err := readStr(buf, pos, slab)
			if err != nil {
				return nil, p2, err
			}
			if p2+1 > len(buf) {
				return nil, p2, fmt.Errorf("frugal: unexpected EOF in map<string:bool>")
			}
			m[k] = buf[p2] != 0
			pos = p2 + 1
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastStrF64:
		m := reuseOrMakeMap[string, float64](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k, p2, err := readStr(buf, pos, slab)
			if err != nil {
				return nil, p2, err
			}
			if p2+8 > len(buf) {
				return nil, p2, fmt.Errorf("frugal: unexpected EOF in map<string:double>")
			}
			m[k] = math.Float64frombits(binary.BigEndian.Uint64(buf[p2:]))
			pos = p2 + 8
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastStrBin:
		m := reuseOrMakeMap[string, []byte](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k, p2, err := readStr(buf, pos, slab)
			if err != nil {
				return nil, p2, err
			}
			v, p3, err := readBin(buf, p2, slab)
			if err != nil {
				return nil, p3, err
			}
			m[k] = v
			pos = p3
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64Str:
		m := reuseOrMakeMap[int64, string](stash, md.rtKey, cnt)
		if md.kIsEnum {
			for i := 0; i < cnt; i++ {
				if pos+4 > len(buf) {
					return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<enum:string>")
				}
				k := int64(int32(binary.BigEndian.Uint32(buf[pos:])))
				v, p2, err := readStr(buf, pos+4, slab)
				if err != nil {
					return nil, p2, err
				}
				m[k] = v
				pos = p2
			}
		} else {
			for i := 0; i < cnt; i++ {
				if pos+8 > len(buf) {
					return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i64:string>")
				}
				k := int64(binary.BigEndian.Uint64(buf[pos:]))
				v, p2, err := readStr(buf, pos+8, slab)
				if err != nil {
					return nil, p2, err
				}
				m[k] = v
				pos = p2
			}
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64I64:
		m := reuseOrMakeMap[int64, int64](stash, md.rtKey, cnt)
		switch {
		case !md.kIsEnum && !md.vIsEnum:
			for i := 0; i < cnt; i++ {
				k := int64(binary.BigEndian.Uint64(buf[pos:]))
				v := int64(binary.BigEndian.Uint64(buf[pos+8:]))
				m[k] = v
				pos += 16
			}
		case md.kIsEnum && md.vIsEnum:
			for i := 0; i < cnt; i++ {
				k := int64(int32(binary.BigEndian.Uint32(buf[pos:])))
				v := int64(int32(binary.BigEndian.Uint32(buf[pos+4:])))
				m[k] = v
				pos += 8
			}
		case md.kIsEnum:
			for i := 0; i < cnt; i++ {
				k := int64(int32(binary.BigEndian.Uint32(buf[pos:])))
				v := int64(binary.BigEndian.Uint64(buf[pos+4:]))
				m[k] = v
				pos += 12
			}
		default:
			for i := 0; i < cnt; i++ {
				k := int64(binary.BigEndian.Uint64(buf[pos:]))
				v := int64(int32(binary.BigEndian.Uint32(buf[pos+8:])))
				m[k] = v
				pos += 12
			}
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64I32:
		m := reuseOrMakeMap[int64, int32](stash, md.rtKey, cnt)
		if md.kIsEnum {
			for i := 0; i < cnt; i++ {
				k := int64(int32(binary.BigEndian.Uint32(buf[pos:])))
				v := int32(binary.BigEndian.Uint32(buf[pos+4:]))
				m[k] = v
				pos += 8
			}
		} else {
			for i := 0; i < cnt; i++ {
				k := int64(binary.BigEndian.Uint64(buf[pos:]))
				v := int32(binary.BigEndian.Uint32(buf[pos+8:]))
				m[k] = v
				pos += 12
			}
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64I16:
		m := reuseOrMakeMap[int64, int16](stash, md.rtKey, cnt)
		if md.kIsEnum {
			for i := 0; i < cnt; i++ {
				k := int64(int32(binary.BigEndian.Uint32(buf[pos:])))
				v := int16(binary.BigEndian.Uint16(buf[pos+4:]))
				m[k] = v
				pos += 6
			}
		} else {
			for i := 0; i < cnt; i++ {
				k := int64(binary.BigEndian.Uint64(buf[pos:]))
				v := int16(binary.BigEndian.Uint16(buf[pos+8:]))
				m[k] = v
				pos += 10
			}
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI32Str:
		m := reuseOrMakeMap[int32, string](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			if pos+4 > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i32:string>")
			}
			k := int32(binary.BigEndian.Uint32(buf[pos:]))
			v, p2, err := readStr(buf, pos+4, slab)
			if err != nil {
				return nil, p2, err
			}
			m[k] = v
			pos = p2
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI16I16:
		m := reuseOrMakeMap[int16, int16](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k := int16(binary.BigEndian.Uint16(buf[pos:]))
			v := int16(binary.BigEndian.Uint16(buf[pos+2:]))
			m[k] = v
			pos += 4
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI32I32:
		m := reuseOrMakeMap[int32, int32](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k := int32(binary.BigEndian.Uint32(buf[pos:]))
			v := int32(binary.BigEndian.Uint32(buf[pos+4:]))
			m[k] = v
			pos += 8
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI32I64:
		m := reuseOrMakeMap[int32, int64](stash, md.rtKey, cnt)
		if md.vIsEnum {
			for i := 0; i < cnt; i++ {
				k := int32(binary.BigEndian.Uint32(buf[pos:]))
				v := int64(int32(binary.BigEndian.Uint32(buf[pos+4:])))
				m[k] = v
				pos += 8
			}
		} else {
			for i := 0; i < cnt; i++ {
				k := int32(binary.BigEndian.Uint32(buf[pos:]))
				v := int64(binary.BigEndian.Uint64(buf[pos+4:]))
				m[k] = v
				pos += 12
			}
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI16Str:
		m := reuseOrMakeMap[int16, string](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			if pos+2 > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i16:string>")
			}
			k := int16(binary.BigEndian.Uint16(buf[pos:]))
			v, p2, err := readStr(buf, pos+2, slab)
			if err != nil {
				return nil, p2, err
			}
			m[k] = v
			pos = p2
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI8Str:
		m := reuseOrMakeMap[int8, string](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			if pos+1 > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i8:string>")
			}
			k := int8(buf[pos])
			v, p2, err := readStr(buf, pos+1, slab)
			if err != nil {
				return nil, p2, err
			}
			m[k] = v
			pos = p2
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastStrListStr:
		m := reuseOrMakeMap[string, []string](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k, p2, err := readStr(buf, pos, slab)
			if err != nil {
				return nil, p2, err
			}
			v, p3, err := readStrSlice(buf, p2, slab, stash)
			if err != nil {
				return nil, p3, err
			}
			m[k] = v
			pos = p3
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64ListStr:
		m := reuseOrMakeMap[int64, []string](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			if pos+8 > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i64:list<string>>")
			}
			k := int64(binary.BigEndian.Uint64(buf[pos:]))
			v, p2, err := readStrSlice(buf, pos+8, slab, stash)
			if err != nil {
				return nil, p2, err
			}
			m[k] = v
			pos = p2
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI32ListStr:
		m := reuseOrMakeMap[int32, []string](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			if pos+4 > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i32:list<string>>")
			}
			k := int32(binary.BigEndian.Uint32(buf[pos:]))
			v, p2, err := readStrSlice(buf, pos+4, slab, stash)
			if err != nil {
				return nil, p2, err
			}
			m[k] = v
			pos = p2
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastStrListI64:
		m := reuseOrMakeMap[string, []int64](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k, p2, err := readStr(buf, pos, slab)
			if err != nil {
				return nil, p2, err
			}
			v, p3, err := readI64Slice(buf, p2, slab)
			if err != nil {
				return nil, p3, err
			}
			m[k] = v
			pos = p3
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastStrListI32:
		m := reuseOrMakeMap[string, []int32](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k, p2, err := readStr(buf, pos, slab)
			if err != nil {
				return nil, p2, err
			}
			v, p3, err := readI32Slice(buf, p2, slab)
			if err != nil {
				return nil, p3, err
			}
			m[k] = v
			pos = p3
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64ListI64:
		m := reuseOrMakeMap[int64, []int64](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			if pos+8 > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i64:list<i64>>")
			}
			k := int64(binary.BigEndian.Uint64(buf[pos:]))
			v, p2, err := readI64Slice(buf, pos+8, slab)
			if err != nil {
				return nil, p2, err
			}
			m[k] = v
			pos = p2
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64ListI32:
		m := reuseOrMakeMap[int64, []int32](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			if pos+8 > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i64:list<i32>>")
			}
			k := int64(binary.BigEndian.Uint64(buf[pos:]))
			v, p2, err := readI32Slice(buf, pos+8, slab)
			if err != nil {
				return nil, p2, err
			}
			m[k] = v
			pos = p2
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64Bool:
		m := reuseOrMakeMap[int64, bool](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k := int64(binary.BigEndian.Uint64(buf[pos:]))
			m[k] = buf[pos+8] != 0
			pos += 9
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64F64:
		m := reuseOrMakeMap[int64, float64](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k := int64(binary.BigEndian.Uint64(buf[pos:]))
			v := math.Float64frombits(binary.BigEndian.Uint64(buf[pos+8:]))
			m[k] = v
			pos += 16
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI32Bool:
		m := reuseOrMakeMap[int32, bool](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k := int32(binary.BigEndian.Uint32(buf[pos:]))
			m[k] = buf[pos+4] != 0
			pos += 5
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI32F64:
		m := reuseOrMakeMap[int32, float64](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			k := int32(binary.BigEndian.Uint32(buf[pos:]))
			v := math.Float64frombits(binary.BigEndian.Uint64(buf[pos+4:]))
			m[k] = v
			pos += 12
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64Bin:
		m := reuseOrMakeMap[int64, []byte](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			if pos+8 > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i64:binary>")
			}
			k := int64(binary.BigEndian.Uint64(buf[pos:]))
			v, p2, err := readBin(buf, pos+8, slab)
			if err != nil {
				return nil, p2, err
			}
			m[k] = v
			pos = p2
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI32Bin:
		m := reuseOrMakeMap[int32, []byte](stash, md.rtKey, cnt)
		for i := 0; i < cnt; i++ {
			if pos+4 > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i32:binary>")
			}
			k := int32(binary.BigEndian.Uint32(buf[pos:]))
			v, p2, err := readBin(buf, pos+4, slab)
			if err != nil {
				return nil, p2, err
			}
			m[k] = v
			pos = p2
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64Ptr:
		m := reuseOrMakeMap[int64, unsafe.Pointer](stash, md.rtKey, cnt)
		if cnt == 0 {
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		kSize := 8
		if md.kIsEnum {
			kSize = 4
		}
		if md.vBacking != nil {
			vProg, err := md.resolveDecProg(false)
			if err != nil {
				return nil, pos, err
			}
			var vBase unsafe.Pointer
			var vIdx int
			vStride := md.v.V.S.Size()
			child := cur.getChild(depth)
			for i := 0; i < cnt; i++ {
				if pos+kSize > len(buf) {
					return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i64:*struct>")
				}
				var k int64
				if md.kIsEnum {
					k = int64(int32(binary.BigEndian.Uint32(buf[pos:])))
				} else {
					k = int64(binary.BigEndian.Uint64(buf[pos:]))
				}
				pos += kSize
				var ep unsafe.Pointer
				if stash != nil {
					ep = stash.popStruct(md.vStructKey)
				}
				if ep == nil {
					if vBase == nil {
						vBase = md.vBacking.alloc(cnt - i)
						vIdx = 0
					}
					ep = unsafe.Add(vBase, uintptr(vIdx)*vStride)
					vIdx++
				}
				consumed, err := runDecode(vProg, buf[pos:], ep, slab, child, depth+1, stash)
				if err != nil {
					return nil, pos + consumed, err
				}
				pos += consumed
				m[k] = ep
			}
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		if md.v.T == defs.T_map {
			for i := 0; i < cnt; i++ {
				if pos+kSize > len(buf) {
					return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i64:map>")
				}
				var k int64
				if md.kIsEnum {
					k = int64(int32(binary.BigEndian.Uint32(buf[pos:])))
				} else {
					k = int64(binary.BigEndian.Uint64(buf[pos:]))
				}
				pos += kSize
				var subMapPtr unsafe.Pointer
				var err error
				subMapPtr, pos, err = decodeMap(md.vMapDesc, buf, pos, slab, cur, depth, stash)
				if err != nil {
					return nil, pos, err
				}
				m[k] = subMapPtr
			}
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		for i := 0; i < cnt; i++ {
			if pos+kSize > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i64:ptr>")
			}
			var k int64
			if md.kIsEnum {
				k = int64(int32(binary.BigEndian.Uint32(buf[pos:])))
			} else {
				k = int64(binary.BigEndian.Uint64(buf[pos:]))
			}
			pos += kSize
			var vp unsafe.Pointer
			var err error
			vp, pos, err = decodePtrElem(md.v, buf, pos, slab, md.opts, cur, depth, stash)
			if err != nil {
				return nil, pos, err
			}
			m[k] = vp
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI32Ptr:
		m := reuseOrMakeMap[int32, unsafe.Pointer](stash, md.rtKey, cnt)
		if cnt == 0 {
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		if md.vBacking != nil {
			vProg, err := md.resolveDecProg(false)
			if err != nil {
				return nil, pos, err
			}
			var vBase unsafe.Pointer
			var vIdx int
			vStride := md.v.V.S.Size()
			for i := 0; i < cnt; i++ {
				if pos+4 > len(buf) {
					return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i32:*struct>")
				}
				k := int32(binary.BigEndian.Uint32(buf[pos:]))
				pos += 4
				var ep unsafe.Pointer
				if stash != nil {
					ep = stash.popStruct(md.vStructKey)
				}
				if ep == nil {
					if vBase == nil {
						vBase = md.vBacking.alloc(cnt - i)
						vIdx = 0
					}
					ep = unsafe.Add(vBase, uintptr(vIdx)*vStride)
					vIdx++
				}
				consumed, err := runDecode(vProg, buf[pos:], ep, slab, cur.getChild(depth), depth+1, stash)
				if err != nil {
					return nil, pos + consumed, err
				}
				pos += consumed
				m[k] = ep
			}
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		if md.v.T == defs.T_map {
			for i := 0; i < cnt; i++ {
				if pos+4 > len(buf) {
					return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i32:map>")
				}
				k := int32(binary.BigEndian.Uint32(buf[pos:]))
				pos += 4
				var subMapPtr unsafe.Pointer
				var err error
				subMapPtr, pos, err = decodeMap(md.vMapDesc, buf, pos, slab, cur, depth, stash)
				if err != nil {
					return nil, pos, err
				}
				m[k] = subMapPtr
			}
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		for i := 0; i < cnt; i++ {
			if pos+4 > len(buf) {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i32:ptr>")
			}
			k := int32(binary.BigEndian.Uint32(buf[pos:]))
			pos += 4
			var vp unsafe.Pointer
			var err error
			vp, pos, err = decodePtrElem(md.v, buf, pos, slab, md.opts, cur, depth, stash)
			if err != nil {
				return nil, pos, err
			}
			m[k] = vp
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastStrPtr:
		m := reuseOrMakeMap[string, unsafe.Pointer](stash, md.rtKey, cnt)
		if cnt == 0 {
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		if md.vBacking != nil {
			vProg, err := md.resolveDecProg(false)
			if err != nil {
				return nil, pos, err
			}
			var vBase unsafe.Pointer
			var vIdx int
			vStride := md.v.V.S.Size()
			child := cur.getChild(depth)
			for i := 0; i < cnt; i++ {
				k, p2, err := readStr(buf, pos, slab)
				if err != nil {
					return nil, p2, err
				}
				pos = p2
				var ep unsafe.Pointer
				if stash != nil {
					ep = stash.popStruct(md.vStructKey)
				}
				if ep == nil {
					if vBase == nil {
						vBase = md.vBacking.alloc(cnt - i)
						vIdx = 0
					}
					ep = unsafe.Add(vBase, uintptr(vIdx)*vStride)
					vIdx++
				}
				consumed, err := runDecode(vProg, buf[pos:], ep, slab, child, depth+1, stash)
				if err != nil {
					return nil, pos + consumed, err
				}
				pos += consumed
				m[k] = ep
			}
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		if md.v.T == defs.T_map {
			for i := 0; i < cnt; i++ {
				k, p2, err := readStr(buf, pos, slab)
				if err != nil {
					return nil, p2, err
				}
				pos = p2
				var subMapPtr unsafe.Pointer
				subMapPtr, pos, err = decodeMap(md.vMapDesc, buf, pos, slab, cur, depth, stash)
				if err != nil {
					return nil, pos, err
				}
				m[k] = subMapPtr
			}
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		for i := 0; i < cnt; i++ {
			k, p2, err := readStr(buf, pos, slab)
			if err != nil {
				return nil, p2, err
			}
			pos = p2
			var vp unsafe.Pointer
			vp, pos, err = decodePtrElem(md.v, buf, pos, slab, md.opts, cur, depth, stash)
			if err != nil {
				return nil, pos, err
			}
			m[k] = vp
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI32ListRef:
		m := reuseOrMakeMap[int32, []unsafe.Pointer](stash, md.rtKey, cnt)
		var prog *decProg
		var stride uintptr
		var child *decCtxBuf
		for i := 0; i < cnt; i++ {
			if len(buf)-pos < 4 {
				return nil, pos, fmt.Errorf("frugal: unexpected EOF decoding i32")
			}
			k := int32(binary.BigEndian.Uint32(buf[pos:]))
			pos += 4
			var row []unsafe.Pointer
			var err error
			// Resolve the child lazily. Preserve the original handling of
			// unexpected element tags and malformed list lengths.
			count := -1
			if len(buf)-pos >= 5 && buf[pos] == byte(md.v.V.Tag()) {
				count = int(int32(binary.BigEndian.Uint32(buf[pos+1:])))
			}
			switch {
			case count == 0:
				row = emptyPtrSlice
				pos += 5
			case count > 0 && count <= len(buf)-pos-5:
				if md.vMapDesc != nil {
					pos, err = decodeMapList(md.vMapDesc, buf, pos+5, count, unsafe.Pointer(&row), slab, cur, depth, stash)
					break
				}
				if prog == nil {
					prog, err = md.resolveDecProg(false)
					if err != nil {
						return nil, pos + 5, err
					}
					child = cur.getChild(depth)
					stride = md.v.V.V.S.Size()
				}
				// Keep a separate backing allocation for each key so that a
				// retained child cannot pin objects from discarded lists.
				if stash == nil {
					row, pos, err = readFreshRow(md.vBacking, prog, count, buf, pos+5, slab, child, depth, stride)
				} else {
					row, pos, err = readPtrStructSlice(md, prog, nil, 0, buf, pos, slab, child, depth, stash)
				}
			default:
				var other []unsafe.Pointer
				pos, err = decodeElem(md.v, md.vMapDesc, nil, buf, pos, unsafe.Pointer(&other), slab, md.opts, cur, depth, stash)
				row = other
			}
			if err != nil {
				return nil, pos, err
			}
			m[k] = row
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastI64ListPtr:
		m := reuseOrMakeMap[int64, []unsafe.Pointer](stash, md.rtKey, cnt)
		if cnt == 0 {
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		vProg, err := md.resolveDecProg(false)
		if err != nil {
			return nil, pos, err
		}
		child := cur.getChild(depth)
		var block mapChildBlock
		if md.kIsEnum {
			for i := 0; i < cnt; i++ {
				if pos+4 > len(buf) {
					return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<enum:list<*struct>>")
				}
				k := int64(int32(binary.BigEndian.Uint32(buf[pos:])))
				pos += 4
				var list []unsafe.Pointer
				list, pos, err = readPtrStructSlice(md, vProg, &block, cnt-i, buf, pos, slab, child, depth, stash)
				if err != nil {
					return nil, pos, err
				}
				m[k] = list
			}
		} else {
			for i := 0; i < cnt; i++ {
				if pos+8 > len(buf) {
					return nil, pos, fmt.Errorf("frugal: unexpected EOF in map<i64:list<*struct>>")
				}
				k := int64(binary.BigEndian.Uint64(buf[pos:]))
				pos += 8
				var list []unsafe.Pointer
				list, pos, err = readPtrStructSlice(md, vProg, &block, cnt-i, buf, pos, slab, child, depth, stash)
				if err != nil {
					return nil, pos, err
				}
				m[k] = list
			}
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastStrListPtr:
		m := reuseOrMakeMap[string, []unsafe.Pointer](stash, md.rtKey, cnt)
		if cnt == 0 {
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		vProg, err := md.resolveDecProg(false)
		if err != nil {
			return nil, pos, err
		}
		child := cur.getChild(depth)
		var block mapChildBlock
		for i := 0; i < cnt; i++ {
			k, p2, err := readStr(buf, pos, slab)
			if err != nil {
				return nil, p2, err
			}
			pos = p2
			var list []unsafe.Pointer
			list, pos, err = readPtrStructSlice(md, vProg, &block, cnt-i, buf, pos, slab, child, depth, stash)
			if err != nil {
				return nil, pos, err
			}
			m[k] = list
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	case mapFastPtrPtr:
		m := reuseOrMakeMap[unsafe.Pointer, unsafe.Pointer](stash, md.rtKey, cnt)
		if cnt == 0 {
			return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
		}
		var kProg, vProg *decProg
		var err error
		var kBase, vBase unsafe.Pointer
		var kIdx, vIdx int
		var kStride, vStride uintptr
		if md.kBacking != nil {
			if kProg, err = md.resolveDecProg(true); err != nil {
				return nil, pos, err
			}
			kStride = md.k.V.S.Size()
		}
		if md.vBacking != nil {
			if vProg, err = md.resolveDecProg(false); err != nil {
				return nil, pos, err
			}
			vStride = md.v.V.S.Size()
		}
		child := cur.getChild(depth)
		for i := 0; i < cnt; i++ {
			var kp unsafe.Pointer
			if md.kBacking != nil {
				if stash != nil {
					kp = stash.popStruct(md.kStructKey)
				}
				if kp == nil {
					if kBase == nil {
						kBase = md.kBacking.alloc(cnt - i)
						kIdx = 0
					}
					kp = unsafe.Add(kBase, uintptr(kIdx)*kStride)
					kIdx++
				}
				consumed, err := runDecode(kProg, buf[pos:], kp, slab, child, depth+1, stash)
				if err != nil {
					return nil, pos + consumed, err
				}
				pos += consumed
			} else {
				kp, pos, err = decodePtrElem(md.k, buf, pos, slab, md.opts, cur, depth, stash)
				if err != nil {
					return nil, pos, err
				}
			}

			var vp unsafe.Pointer
			if md.vBacking != nil {
				if stash != nil {
					vp = stash.popStruct(md.vStructKey)
				}
				if vp == nil {
					if vBase == nil {
						vBase = md.vBacking.alloc(cnt - i)
						vIdx = 0
					}
					vp = unsafe.Add(vBase, uintptr(vIdx)*vStride)
					vIdx++
				}
				consumed, err := runDecode(vProg, buf[pos:], vp, slab, child, depth+1, stash)
				if err != nil {
					return nil, pos + consumed, err
				}
				pos += consumed
			} else if md.v.T == defs.T_map {
				vp, pos, err = decodeMap(md.vMapDesc, buf, pos, slab, cur, depth, stash)
				if err != nil {
					return nil, pos, err
				}
			} else {
				vp, pos, err = decodePtrElem(md.v, buf, pos, slab, md.opts, cur, depth, stash)
				if err != nil {
					return nil, pos, err
				}
			}
			m[kp] = vp
		}
		return *(*unsafe.Pointer)(unsafe.Pointer(&m)), pos, nil
	}

	// General SwissMap-safe path using reflect.MakeMapWithSize + batch backing slices for pointer structs!
	var raw unsafe.Pointer
	if stash != nil {
		raw = stash.popMap(md.rtKey)
	}
	if cnt == 0 {
		if raw == nil {
			raw = reflect.MakeMapWithSize(md.rt, 0).UnsafePointer()
		}
		return raw, pos, nil
	}

	var kBase, vBase unsafe.Pointer
	var kIdx, vIdx int
	var kStride, vStride uintptr
	var kProg, vProg *decProg
	var err error
	kIsPtrStruct := md.kBacking != nil
	vIsPtrStruct := md.v.T == defs.T_pointer && md.vBacking != nil
	if kIsPtrStruct {
		if kProg, err = md.resolveDecProg(true); err != nil {
			return nil, pos, err
		}
		kStride = md.k.V.S.Size()
	} else if md.k.T == defs.T_struct {
		if kProg, err = md.resolveDecProg(true); err != nil {
			return nil, pos, err
		}
	}
	if vIsPtrStruct {
		if vProg, err = md.resolveDecProg(false); err != nil {
			return nil, pos, err
		}
		vStride = md.v.V.S.Size()
	} else if md.v.T == defs.T_struct {
		if vProg, err = md.resolveDecProg(false); err != nil {
			return nil, pos, err
		}
	}

	sc := md.getScratch()
	var mv reflect.Value
	if raw != nil {
		*(*unsafe.Pointer)(sc.mp) = raw
		mv = sc.mv
	} else {
		mv = reflect.MakeMapWithSize(md.rt, cnt)
		raw = mv.UnsafePointer()
	}

	for i := 0; i < cnt; i++ {
		if kIsPtrStruct {
			var ep unsafe.Pointer
			if stash != nil {
				ep = stash.popStruct(md.kStructKey)
			}
			if ep == nil {
				if kBase == nil {
					kBase = md.kBacking.alloc(cnt - i)
					kIdx = 0
				}
				ep = unsafe.Add(kBase, uintptr(kIdx)*kStride)
				kIdx++
			}
			consumed, err := runDecode(kProg, buf[pos:], ep, slab, cur.getChild(depth), depth+1, stash)
			if err != nil {
				md.putDecScratch(sc)
				return nil, pos + consumed, err
			}
			pos += consumed
			*(*unsafe.Pointer)(sc.kp) = ep
		} else {
			if !md.k.IsSimpleType() {
				sc.kv.SetZero()
			}
			pos, err = decodeElem(md.k, md.kMapDesc, kProg, buf, pos, sc.kp, slab, md.opts, cur, depth, stash)
			if err != nil {
				md.putDecScratch(sc)
				return nil, pos, err
			}
		}

		if vIsPtrStruct {
			var ep unsafe.Pointer
			if stash != nil {
				ep = stash.popStruct(md.vStructKey)
			}
			if ep == nil {
				if vBase == nil {
					vBase = md.vBacking.alloc(cnt - i)
					vIdx = 0
				}
				ep = unsafe.Add(vBase, uintptr(vIdx)*vStride)
				vIdx++
			}
			consumed, err := runDecode(vProg, buf[pos:], ep, slab, cur.getChild(depth), depth+1, stash)
			if err != nil {
				md.putDecScratch(sc)
				return nil, pos + consumed, err
			}
			pos += consumed
			*(*unsafe.Pointer)(sc.vp) = ep
		} else {
			// Reset non-scalar value slot before decoding to avoid stale fields/slices.
			if !md.v.IsSimpleType() {
				sc.vv.SetZero()
			}
			pos, err = decodeElem(md.v, md.vMapDesc, vProg, buf, pos, sc.vp, slab, md.opts, cur, depth, stash)
			if err != nil {
				md.putDecScratch(sc)
				return nil, pos, err
			}
		}
		mv.SetMapIndex(sc.kv, sc.vv)
	}
	md.putDecScratch(sc)
	return raw, pos, nil
}

func decodePtrElem(t *defs.Type, buf []byte, pos int, slab *noscanSlab, o opts.Options, cur *decCtxBuf, depth int, stash *reuseStash) (unsafe.Pointer, int, error) {
	var ptr unsafe.Pointer
	if t.V.T == defs.T_string && t.V.S.Kind() == reflect.String {
		ptr = unsafe.Pointer(new(string))
	} else if t.V.T == defs.T_binary && t.V.S.Kind() == reflect.Slice && t.V.S.Elem().Kind() == reflect.Uint8 {
		ptr = unsafe.Pointer(new([]byte))
	} else {
		if stash != nil && t.V.T == defs.T_struct {
			ptr = stash.popStruct(rtypeKey(t.V.S))
		}
		if ptr == nil {
			ptr = reflect.New(t.V.S).UnsafePointer()
		}
	}
	newPos, err := decodeElem(t.V, nil, nil, buf, pos, ptr, slab, o, cur, depth, stash)
	return ptr, newPos, err
}

func decodeElem(t *defs.Type, subMap *mapDesc, cached *decProg, buf []byte, pos int, dst unsafe.Pointer, slab *noscanSlab, o opts.Options, cur *decCtxBuf, depth int, stash *reuseStash) (int, error) {
	switch t.T {
	case defs.T_bool, defs.T_i8:
		if pos+1 > len(buf) {
			return pos, fmt.Errorf("frugal: unexpected EOF decoding byte")
		}
		*(*byte)(dst) = buf[pos]
		return pos + 1, nil
	case defs.T_i16:
		if pos+2 > len(buf) {
			return pos, fmt.Errorf("frugal: unexpected EOF decoding i16")
		}
		*(*uint16)(dst) = binary.BigEndian.Uint16(buf[pos:])
		return pos + 2, nil
	case defs.T_i32:
		if pos+4 > len(buf) {
			return pos, fmt.Errorf("frugal: unexpected EOF decoding i32")
		}
		*(*uint32)(dst) = binary.BigEndian.Uint32(buf[pos:])
		return pos + 4, nil
	case defs.T_enum:
		if pos+4 > len(buf) {
			return pos, fmt.Errorf("frugal: unexpected EOF decoding enum")
		}
		*(*int64)(dst) = int64(int32(binary.BigEndian.Uint32(buf[pos:])))
		return pos + 4, nil
	case defs.T_i64, defs.T_double:
		if pos+8 > len(buf) {
			return pos, fmt.Errorf("frugal: unexpected EOF decoding i64/double")
		}
		*(*uint64)(dst) = binary.BigEndian.Uint64(buf[pos:])
		return pos + 8, nil
	case defs.T_string:
		s, p2, err := readStr(buf, pos, slab)
		if err != nil {
			return p2, err
		}
		*(*string)(dst) = s
		return p2, nil
	case defs.T_binary:
		b, p2, err := readBin(buf, pos, slab)
		if err != nil {
			return p2, err
		}
		*(*[]byte)(dst) = b
		return p2, nil
	case defs.T_map:
		if subMap == nil {
			subMap = newMapDesc(t, o)
		}
		raw, newPos, err := decodeMap(subMap, buf, pos, slab, cur, depth, stash)
		if err != nil {
			return newPos, err
		}
		*(*unsafe.Pointer)(dst) = raw
		return newPos, nil
	case defs.T_list, defs.T_set:
		if pos+5 > len(buf) {
			return pos, fmt.Errorf("frugal: unexpected EOF decoding list/set header")
		}
		et := defs.Tag(buf[pos])
		cnt := int(int32(binary.BigEndian.Uint32(buf[pos+1:])))
		pos += 5
		if cnt < 0 {
			return pos, fmt.Errorf("frugal: negative list/set length %d", cnt)
		}
		if et != t.V.Tag() {
			for i := 0; i < cnt; i++ {
				var err error
				pos, err = skipValue(buf, pos, et)
				if err != nil {
					return pos, err
				}
			}
			return pos, nil
		}
		if cnt == 0 {
			sh := (*sliceHeader)(dst)
			sh.data = zeroSliceBase
			sh.len = 0
			sh.cap = 0
			return pos, nil
		}
		minWire := fixedWireSize[et]
		if minWire <= 0 {
			minWire = 1
		}
		if cnt > (len(buf)-pos)/minWire {
			return pos, fmt.Errorf("frugal: list/set length %d exceeds remaining wire bytes", cnt)
		}
		if t.V.T == defs.T_map && subMap != nil {
			return decodeMapList(subMap, buf, pos, cnt, dst, slab, cur, depth, stash)
		}
		switch {
		case t.V.T == defs.T_string && t.V.S.Kind() == reflect.String:
			var data unsafe.Pointer
			var capN int
			if stash != nil {
				data, capN = stash.popSlice(stringElemKey, cnt)
			}
			var s []string
			if data != nil {
				s = unsafe.Slice((*string)(data), capN)[:cnt]
			} else {
				s = make([]string, cnt)
				data = unsafe.Pointer(unsafe.SliceData(s))
				capN = cnt
			}
			for i := 0; i < cnt; i++ {
				str, p2, err := readStr(buf, pos, slab)
				if err != nil {
					return p2, err
				}
				s[i] = str
				pos = p2
			}
			sh := (*sliceHeader)(dst)
			sh.data = data
			sh.len = cnt
			sh.cap = capN
			return pos, nil
		case t.V.T == defs.T_binary && t.V.S.Kind() == reflect.Slice && t.V.S.Elem().Kind() == reflect.Uint8:
			var data unsafe.Pointer
			var capN int
			if stash != nil {
				data, capN = stash.popSlice(bytesElemKey, cnt)
			}
			var s [][]byte
			if data != nil {
				s = unsafe.Slice((*[]byte)(data), capN)[:cnt]
			} else {
				s = make([][]byte, cnt)
				data = unsafe.Pointer(unsafe.SliceData(s))
				capN = cnt
			}
			for i := 0; i < cnt; i++ {
				b, p2, err := readBin(buf, pos, slab)
				if err != nil {
					return p2, err
				}
				s[i] = b
				pos = p2
			}
			sh := (*sliceHeader)(dst)
			sh.data = data
			sh.len = cnt
			sh.cap = capN
			return pos, nil
			// minWire checked every length above. Enums use four wire
		// bytes but require a sign-extended eight-byte Go value.
		case t.V.T == defs.T_bool || t.V.T == defs.T_i8:
			*(*[]byte)(dst) = slab.allocBytes(buf[pos : pos+cnt])
			return pos + cnt, nil
		case t.V.T == defs.T_i16:
			s := allocNumbers[int16](slab, cnt)
			for i := range s {
				s[i] = int16(binary.BigEndian.Uint16(buf[pos:]))
				pos += 2
			}
			*(*[]int16)(dst) = s
			return pos, nil
		case t.V.T == defs.T_i32:
			s := allocNumbers[int32](slab, cnt)
			for i := range s {
				s[i] = int32(binary.BigEndian.Uint32(buf[pos:]))
				pos += 4
			}
			*(*[]int32)(dst) = s
			return pos, nil
		case t.V.T == defs.T_enum:
			s := allocNumbers[int64](slab, cnt)
			for i := range s {
				s[i] = int64(int32(binary.BigEndian.Uint32(buf[pos:])))
				pos += 4
			}
			*(*[]int64)(dst) = s
			return pos, nil
		case t.V.T == defs.T_i64 || t.V.T == defs.T_double:
			s := allocNumbers[int64](slab, cnt)
			for i := range s {
				s[i] = int64(binary.BigEndian.Uint64(buf[pos:]))
				pos += 8
			}
			*(*[]int64)(dst) = s
			return pos, nil
		case t.V.T == defs.T_pointer && t.V.V.T == defs.T_struct:
			subKey := rtypeKey(t.V.V.S)
			prog, err := resolveDecoder(subKey, t.V.V.S, o)
			if err != nil {
				return pos, err
			}
			var ptrsData unsafe.Pointer
			var ptrsCap int
			if stash != nil {
				ptrsData, ptrsCap = stash.popSlice(rtypeKey(t.V.S), cnt)
			}
			if ptrsData == nil {
				ptrs := make([]unsafe.Pointer, cnt)
				ptrsData = unsafe.Pointer(unsafe.SliceData(ptrs))
				ptrsCap = cnt
			}
			ptrsSlice := unsafe.Slice((*unsafe.Pointer)(ptrsData), cnt)
			var bBase unsafe.Pointer
			var bIdx int
			bStride := t.V.V.S.Size()
			for i := 0; i < cnt; i++ {
				var ep unsafe.Pointer
				if stash != nil {
					ep = stash.popStruct(subKey)
				}
				if ep == nil {
					if bBase == nil {
						rem := cnt - i
						if rem == 1 {
							bBase = reflect.New(t.V.V.S).UnsafePointer()
						} else {
							bBase = reflect.MakeSlice(reflect.SliceOf(t.V.V.S), rem, rem).UnsafePointer()
						}
						bIdx = 0
					}
					ep = unsafe.Add(bBase, uintptr(bIdx)*bStride)
					bIdx++
				}
				ptrsSlice[i] = ep
				consumed, err := runDecode(prog, buf[pos:], ep, slab, cur.getChild(depth), depth+1, stash)
				if err != nil {
					return pos + consumed, err
				}
				pos += consumed
			}
			sh := (*sliceHeader)(dst)
			sh.data = ptrsData
			sh.len = cnt
			sh.cap = ptrsCap
			return pos, nil
		}
		var base unsafe.Pointer
		var capN int
		if stash != nil {
			base, capN = stash.popSlice(rtypeKey(t.V.S), cnt)
		}
		if base == nil {
			sl := reflect.MakeSlice(t.S, cnt, cnt)
			base = sl.UnsafePointer()
			capN = cnt
		}
		sh := (*sliceHeader)(dst)
		sh.data = base
		sh.len = cnt
		sh.cap = capN
		stride := t.V.S.Size()
		var elemProg *decProg
		if t.V.T == defs.T_struct {
			var err error
			if elemProg, err = resolveDecoder(rtypeKey(t.V.S), t.V.S, o); err != nil {
				return pos, err
			}
		}
		for i := 0; i < cnt; i++ {
			var err error
			pos, err = decodeElem(t.V, subMap, elemProg, buf, pos, unsafe.Add(base, uintptr(i)*stride), slab, o, cur, depth, stash)
			if err != nil {
				return pos, err
			}
		}
		return pos, nil
	case defs.T_pointer:
		ptr, newPos, err := decodePtrElem(t, buf, pos, slab, o, cur, depth, stash)
		*(*unsafe.Pointer)(dst) = ptr
		return newPos, err
	default:
		prog := cached
		if prog == nil {
			var err error
			prog, err = resolveDecoder(rtypeKey(t.S), t.S, o)
			if err != nil {
				return pos, err
			}
		}
		consumed, err := runDecode(prog, buf[pos:], dst, slab, cur.getChild(depth), depth+1, stash)
		return pos + consumed, err
	}
}
