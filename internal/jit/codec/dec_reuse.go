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
	"reflect"
	"runtime"
	"sync"
	"unsafe"

	"github.com/cloudwego/frugal/internal/opts"
)

const (
	maxStashMaps    = 256
	maxStashSlices  = 256
	maxStashStructs = 512
	maxHarvestDepth = 16
	seenTableSize   = 1024 // power of 2
	maxStashBuckets = 16
)

var (
	stringElemKey = rtypeKey(reflect.TypeOf(""))
	bytesElemKey  = rtypeKey(reflect.TypeOf(([]byte)(nil)))
)

type mapBucket struct {
	rt   uintptr
	raws []unsafe.Pointer
}

type sliceItem struct {
	data unsafe.Pointer
	cap  int
}

type sliceBucket struct {
	elemRT uintptr
	items  []sliceItem
}

type structBucket struct {
	rt   uintptr
	ptrs []unsafe.Pointer
}

type seenEntry struct {
	ptr      uintptr
	gen      uint32
	wireSize uint16 // saturated input length for this destination, not a validated frame size
	rowPhase uint8  // 1..64 for a destination, zero for non-root entries
}

type reuseStash struct {
	trackStructRanges bool
	skipRows          bool
	leafRows          bool
	renewGroup        uint8 // zero between scheduled row replacements
	bits              [64]uint64
	ranges            []reuseRange
	maps              []mapBucket
	slices            []sliceBucket
	structs           []structBucket
	totalMaps         int
	totalSlices       int
	totalStructs      int
	gen               uint32
	mapIterBusy       bool
	tmpPtr            unsafe.Pointer
	mapIter           reflect.MapIter
	seen              [seenTableSize]seenEntry
}

func (s *reuseStash) nextGen() {
	s.gen++
	if s.gen == 0 {
		clearSlice(s.seen[:])
		s.gen = 1
	}
}

func reuseHash(u uintptr) uintptr {
	return (u >> 4) ^ (u >> 13)
}

// The root is always the first address claimed in a generation. Keep
// its replacement phase in the existing seen slot, so round-robin
// destinations cannot miss a global schedule. The old address is
// compared as an integer only. It never grants permission to reuse.
func (s *reuseStash) markRoot(p unsafe.Pointer, inputSize int) {
	// Fit the hint into seenEntry's padding. A buffer can include
	// subsequent messages. Use it only to decline optional row reuse,
	// never to size allocations or bypass wire validation.
	if inputSize > math.MaxUint16 {
		inputSize = math.MaxUint16
	}
	u := uintptr(p)
	h := reuseHash(u)
	e := &s.seen[h&(seenTableSize-1)]
	phase := uint8(1)
	s.renewGroup = 0
	switch {
	case e.gen == 0:
		// First visit to this slot.
	case e.ptr == u && e.rowPhase != 0:
		phase = e.rowPhase%rowMapRenewalPeriod + 1
		if phase%rowMapRenewalStep == 0 {
			s.renewGroup = phase / rowMapRenewalStep
		}
		// After a large drop most rows would be cleared and then
		// discarded. Keep the outer map but skip walking its rows.
		if int(e.wireSize) > 2*inputSize {
			s.renewGroup = renewEveryGroup
		}
	default:
		// A collision lost the previous phase. Skip row reuse this time.
		s.renewGroup = renewEveryGroup
	}
	*e = seenEntry{ptr: u, gen: s.gen, rowPhase: phase, wireSize: uint16(inputSize)}
}

func (s *reuseStash) markSeen(p unsafe.Pointer) bool {
	u := uintptr(p)
	h := reuseHash(u)
	g := s.gen
	for probe := uintptr(0); probe < 8; probe++ {
		idx := (h + probe) & (seenTableSize - 1)
		e := &s.seen[idx]
		if e.gen != g {
			*e = seenEntry{ptr: u, gen: g}
			return true
		}
		if e.ptr == u {
			return false
		}
	}
	return false
}

func (s *reuseStash) pushMap(rt uintptr, raw unsafe.Pointer) {
	if s.totalMaps >= maxStashMaps || raw == nil {
		return
	}
	for i := range s.maps {
		if s.maps[i].rt == rt {
			s.maps[i].raws = append(s.maps[i].raws, raw)
			s.totalMaps++
			return
		}
	}
	if len(s.maps) >= maxStashBuckets {
		return
	}
	s.maps = append(s.maps, mapBucket{rt: rt, raws: []unsafe.Pointer{raw}})
	s.totalMaps++
}

func (s *reuseStash) popMap(rt uintptr) unsafe.Pointer {
	if s.totalMaps == 0 {
		return nil
	}
	for i := range s.maps {
		if s.maps[i].rt == rt {
			raws := s.maps[i].raws
			n := len(raws)
			if n == 0 {
				return nil
			}
			raw := raws[n-1]
			raws[n-1] = nil
			s.maps[i].raws = raws[:n-1]
			s.totalMaps--
			return raw
		}
	}
	return nil
}

func sliceByteEnd(data unsafe.Pointer, c int, elemSize uintptr) (uintptr, bool) {
	if data == nil || c <= 0 || elemSize == 0 {
		return 0, false
	}
	start := uintptr(data)
	span := uintptr(c) * elemSize
	if span/elemSize != uintptr(c) || start+span < start {
		return 0, false
	}
	return start + span, true
}

// Half-open byte range. Only compare these addresses during harvesting.
// The root and typed buckets keep the reusable allocations alive.
type reuseRange struct{ lo, hi uintptr }

// reserve rejects storage already claimed for another result. In particular,
// the start of an embedded field or a list element can differ from the start
// of its containing allocation, so markSeen alone cannot detect the overlap.
func (s *reuseStash) reserve(data unsafe.Pointer, n int, width uintptr) bool {
	end, ok := sliceByteEnd(data, n, width)
	if !ok {
		return false
	}
	start := uintptr(data)
	if s.markBlocks(start, end) {
		for _, other := range s.ranges {
			if start < other.hi && other.lo < end {
				return false
			}
		}
	}
	s.ranges = append(s.ranges, reuseRange{start, end})
	return true
}

// markBlocks sets one bit per touched eight-byte block. Each 512-byte
// region maps to one word. Mixing higher address bits reduces collisions
// between aligned allocations. Collisions, including those introduced by
// rejected candidates, only cause an exact range check.
func (s *reuseStash) markBlocks(start, end uintptr) bool {
	first, last := start>>3, (end-1)>>3
	conflict := false
	// Bound the work for very large backing arrays.
	if last-first >= 64*uintptr(len(s.bits)) {
		for i := range s.bits {
			s.bits[i] = ^uint64(0)
		}
		return true
	}
	for first <= last {
		i := ((first >> 6) ^ (first >> 14)) & (uintptr(len(s.bits)) - 1)
		mask := ^uint64(0) << (first & 63)
		if first>>6 == last>>6 {
			mask &= ^uint64(0) >> (63 - (last & 63))
		}
		if s.bits[i]&mask != 0 {
			conflict = true
		}
		s.bits[i] |= mask
		first = (first | 63) + 1
	}
	return conflict
}

func (s *reuseStash) pushSlice(elemRT uintptr, data unsafe.Pointer, c int) {
	for i := range s.slices {
		if s.slices[i].elemRT == elemRT {
			s.slices[i].items = append(s.slices[i].items, sliceItem{data: data, cap: c})
			s.totalSlices++
			return
		}
	}
	if len(s.slices) >= maxStashBuckets {
		return
	}
	s.slices = append(s.slices, sliceBucket{elemRT: elemRT, items: []sliceItem{{data: data, cap: c}}})
	s.totalSlices++
}

func (s *reuseStash) popSlice(elemRT uintptr, minCap int) (unsafe.Pointer, int) {
	if s.totalSlices == 0 {
		return nil, 0
	}
	for i := range s.slices {
		if s.slices[i].elemRT == elemRT {
			items := s.slices[i].items
			for j := len(items) - 1; j >= 0; j-- {
				if items[j].cap >= minCap {
					it := items[j]
					last := len(items) - 1
					items[j] = items[last]
					items[last] = sliceItem{}
					s.slices[i].items = items[:last]
					s.totalSlices--
					return it.data, it.cap
				}
			}
			return nil, 0
		}
	}
	return nil, 0
}

func (s *reuseStash) pushStruct(rt uintptr, ptr unsafe.Pointer) {
	if s.totalStructs >= maxStashStructs || ptr == nil {
		return
	}
	for i := range s.structs {
		if s.structs[i].rt == rt {
			s.structs[i].ptrs = append(s.structs[i].ptrs, ptr)
			s.totalStructs++
			return
		}
	}
	if len(s.structs) >= maxStashBuckets {
		return
	}
	s.structs = append(s.structs, structBucket{rt: rt, ptrs: []unsafe.Pointer{ptr}})
	s.totalStructs++
}

func (s *reuseStash) popStruct(rt uintptr) unsafe.Pointer {
	if s.totalStructs == 0 {
		return nil
	}
	for i := range s.structs {
		if s.structs[i].rt == rt {
			ptrs := s.structs[i].ptrs
			n := len(ptrs)
			if n == 0 {
				return nil
			}
			p := ptrs[n-1]
			ptrs[n-1] = nil
			s.structs[i].ptrs = ptrs[:n-1]
			s.totalStructs--
			return p
		}
	}
	return nil
}

func (s *reuseStash) hasStruct(rt uintptr) bool {
	if s.totalStructs == 0 {
		return false
	}
	for i := range s.structs {
		if s.structs[i].rt == rt {
			return len(s.structs[i].ptrs) > 0
		}
	}
	return false
}

func (s *reuseStash) wipe() {
	if len(s.ranges) > 0 {
		s.ranges = s.ranges[:0]
		s.bits = [64]uint64{}
	}
	if s.totalMaps > 0 {
		for i := range s.maps {
			raws := s.maps[i].raws
			if len(raws) > 0 {
				clearSlice(raws)
				s.maps[i].raws = raws[:0]
			}
		}
		s.totalMaps = 0
	}
	if s.totalSlices > 0 {
		for i := range s.slices {
			items := s.slices[i].items
			if len(items) > 0 {
				clearSlice(items)
				s.slices[i].items = items[:0]
			}
		}
		s.totalSlices = 0
	}
	if s.totalStructs > 0 {
		for i := range s.structs {
			ptrs := s.structs[i].ptrs
			if len(ptrs) > 0 {
				clearSlice(ptrs)
				s.structs[i].ptrs = ptrs[:0]
			}
		}
		s.totalStructs = 0
	}
	s.tmpPtr = nil
	s.mapIter.Reset(reflect.Value{})
}

func (s *reuseStash) reset() {
	s.wipe()
	s.ranges = nil
	s.maps = nil
	s.slices = nil
	s.structs = nil
}

// --- Lazy Reuse Plan Compilation ---

type reuseFieldKind uint8

const (
	reuseFieldMap reuseFieldKind = iota
	reuseFieldSlice
	reuseFieldPtrStruct
	reuseFieldInlineStruct
)

type reuseMapKind uint8

const (
	reuseMapGeneric reuseMapKind = iota
	reuseMapStrStr
	reuseMapStrI64
	reuseMapStrI32
	reuseMapStrBool
	reuseMapStrF64
	reuseMapStrBin
	reuseMapI64Str
	reuseMapI64I64
	reuseMapI64I32
	reuseMapI64I16
	reuseMapI64Bool
	reuseMapI64F64
	reuseMapI64Bin
	reuseMapI32Str
	reuseMapI32I32
	reuseMapI32I64
	reuseMapI32Bool
	reuseMapI32F64
	reuseMapI32Bin
	reuseMapI16Str
	reuseMapI8Str
	reuseMapStrListStr
	reuseMapI64ListStr
	reuseMapI32ListStr
	reuseMapStrListI64
	reuseMapStrListI32
	reuseMapI64ListI64
	reuseMapI64ListI32
	reuseMapI64Ptr
	reuseMapI32Ptr
	reuseMapStrPtr
	reuseMapI32Rows
)

type reuseSliceKind uint8

const (
	reuseSliceGeneric reuseSliceKind = iota
	reuseSliceNoscan
	reuseSliceString
	reuseSliceBinary
	reuseSlicePtrStruct
	reuseSliceStruct
	reuseSliceMap
)

type reuseMapInfo struct {
	rt       reflect.Type
	rtKey    uintptr
	kind     reuseMapKind
	kPtrPlan *reusePlan
	vPtrPlan *reusePlan
	vMapInfo *reuseMapInfo
	row      *reuseRow
}

type reuseField struct {
	offset    uintptr
	kind      reuseFieldKind
	ft        reflect.Type
	elemKey   uintptr
	elemSize  uintptr
	sliceKind reuseSliceKind
	mapInfo   *reuseMapInfo
	subPlan   *reusePlan
	row       *reuseRow
}

type reusePlan struct {
	trackStructRanges bool
	skipRows          bool
	leafRows          bool
	vt                reflect.Type
	rtKey             uintptr
	size              uintptr
	hasContainers     bool
	isNoscan          bool
	fields            []reuseField
}

var (
	reusePlanMu  sync.Mutex
	reusePlanMap = make(map[reflect.Type]*reusePlan)
)

// A struct pointer can refer to the interior of an inline aggregate
// or to an element of a struct slice. Include untagged and unexported
// fields, since the decoder clears the whole struct. For pointer-only
// relationships markSeen is sufficient. Slices always use capacity checks.
func needsStructRanges(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Array:
		return true
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i).Type
			if f.Kind() == reflect.Struct || needsStructRanges(f, seen) {
				return true
			}
		}
	case reflect.Map:
		return needsStructRanges(t.Key(), seen) || needsStructRanges(t.Elem(), seen)
	case reflect.Slice:
		return t.Elem().Kind() == reflect.Struct || needsStructRanges(t.Elem(), seen)
	case reflect.Pointer:
		return needsStructRanges(t.Elem(), seen)
	}
	return false
}

func getReusePlan(prog *decProg) *reusePlan {
	if p := prog.reusePlan.Load(); p != nil {
		return p
	}
	reusePlanMu.Lock()
	plan := buildReusePlanLocked(prog.vt)
	reusePlanMu.Unlock()
	prog.reusePlan.Store(plan)
	return plan
}

func isNoscanType(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		return true
	case reflect.Array:
		return isNoscanType(t.Elem())
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if !isNoscanType(t.Field(i).Type) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func isUnnamedPrimSliceElem(elem reflect.Type) bool {
	if elem.PkgPath() != "" {
		return false
	}
	switch elem.Kind() {
	case reflect.Uint8, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Float64, reflect.Bool:
		return true
	default:
		return false
	}
}

func buildReuseMapInfoLocked(ft reflect.Type) *reuseMapInfo {
	mi := &reuseMapInfo{
		rt:    ft,
		rtKey: rtypeKey(ft),
		kind:  classifyReuseMap(ft),
	}
	k := ft.Key()
	v := ft.Elem()
	if mi.kind == reuseMapI32Rows {
		mi.row = buildMapRowLocked(v, 0)
	}
	if k.Kind() == reflect.Pointer && k.Elem().Kind() == reflect.Struct {
		mi.kPtrPlan = buildReusePlanLocked(k.Elem())
	}
	if v.Kind() == reflect.Pointer && v.Elem().Kind() == reflect.Struct {
		mi.vPtrPlan = buildReusePlanLocked(v.Elem())
	} else if v.Kind() == reflect.Map {
		mi.vMapInfo = buildReuseMapInfoLocked(v)
	}
	return mi
}

func classifyReuseMap(ft reflect.Type) reuseMapKind {
	if ft.PkgPath() != "" {
		return reuseMapGeneric
	}
	k, v := ft.Key(), ft.Elem()
	kNamed := k.PkgPath() != ""
	vNamed := v.PkgPath() != ""
	kIsStr := !kNamed && k.Kind() == reflect.String
	kIsI64Pure := !kNamed && k.Kind() == reflect.Int64
	kIsI64 := k.Kind() == reflect.Int64 && k.Size() == 8 // includes named Thrift enums
	kIsI32 := !kNamed && k.Kind() == reflect.Int32

	vIsStr := !vNamed && v.Kind() == reflect.String
	vIsI64 := v.Kind() == reflect.Int64 && v.Size() == 8
	vIsI32 := !vNamed && v.Kind() == reflect.Int32
	vIsI16 := !vNamed && v.Kind() == reflect.Int16
	vIsBin := !vNamed && v.Kind() == reflect.Slice && v.Elem().Kind() == reflect.Uint8 && v.Elem().PkgPath() == ""
	vIsSlice := !vNamed && v.Kind() == reflect.Slice && v.Elem().PkgPath() == ""
	vIsPtrOrMap := (v.Kind() == reflect.Pointer || v.Kind() == reflect.Map) && v.Size() == 8

	switch {
	case kIsI32 && v == reflect.TypeOf([]map[string]string(nil)):
		return reuseMapI32Rows
	case kIsStr && vIsStr:
		return reuseMapStrStr
	case kIsStr && vIsI64:
		return reuseMapStrI64
	case kIsStr && vIsI32:
		return reuseMapStrI32
	case kIsStr && !vNamed && v.Kind() == reflect.Bool:
		return reuseMapStrBool
	case kIsStr && !vNamed && v.Kind() == reflect.Float64:
		return reuseMapStrF64
	case kIsStr && vIsBin:
		return reuseMapStrBin
	case kIsStr && vIsSlice && v.Elem().Kind() == reflect.String:
		return reuseMapStrListStr
	case kIsStr && vIsSlice && v.Elem().Kind() == reflect.Int64:
		return reuseMapStrListI64
	case kIsStr && vIsSlice && v.Elem().Kind() == reflect.Int32:
		return reuseMapStrListI32
	case kIsStr && vIsPtrOrMap:
		return reuseMapStrPtr
	case kIsI64 && vIsStr:
		return reuseMapI64Str
	case kIsI64 && vIsI64:
		return reuseMapI64I64
	case kIsI64 && vIsI32:
		return reuseMapI64I32
	case kIsI64 && vIsI16:
		return reuseMapI64I16
	case kIsI64 && vIsPtrOrMap:
		return reuseMapI64Ptr
	case kIsI64Pure && !vNamed && v.Kind() == reflect.Bool:
		return reuseMapI64Bool
	case kIsI64Pure && !vNamed && v.Kind() == reflect.Float64:
		return reuseMapI64F64
	case kIsI64Pure && vIsBin:
		return reuseMapI64Bin
	case kIsI64Pure && vIsSlice && v.Elem().Kind() == reflect.String:
		return reuseMapI64ListStr
	case kIsI64Pure && vIsSlice && v.Elem().Kind() == reflect.Int64:
		return reuseMapI64ListI64
	case kIsI64Pure && vIsSlice && v.Elem().Kind() == reflect.Int32:
		return reuseMapI64ListI32
	case kIsI32 && vIsStr:
		return reuseMapI32Str
	case kIsI32 && vIsI32:
		return reuseMapI32I32
	case kIsI32 && vIsI64:
		return reuseMapI32I64
	case kIsI32 && vIsPtrOrMap:
		return reuseMapI32Ptr
	case kIsI32 && !vNamed && v.Kind() == reflect.Bool:
		return reuseMapI32Bool
	case kIsI32 && !vNamed && v.Kind() == reflect.Float64:
		return reuseMapI32F64
	case kIsI32 && vIsBin:
		return reuseMapI32Bin
	case kIsI32 && vIsSlice && v.Elem().Kind() == reflect.String:
		return reuseMapI32ListStr
	case !kNamed && k.Kind() == reflect.Int16 && vIsStr:
		return reuseMapI16Str
	case !kNamed && k.Kind() == reflect.Int8 && vIsStr:
		return reuseMapI8Str
	default:
		return reuseMapGeneric
	}
}

func buildReusePlanLocked(vt reflect.Type) *reusePlan {
	if p, ok := reusePlanMap[vt]; ok {
		return p
	}
	plan := &reusePlan{
		vt:                vt,
		rtKey:             rtypeKey(vt),
		trackStructRanges: needsStructRanges(vt, make(map[reflect.Type]bool)),
		skipRows:          containsStructList(vt, make(map[reflect.Type]bool)),
		size:              vt.Size(),
		isNoscan:          isNoscanType(vt),
	}
	// Register before recursing to handle cyclic/self-referential structs safely.
	reusePlanMap[vt] = plan

	if vt.Kind() != reflect.Struct {
		return plan
	}

	n := vt.NumField()
	for i := 0; i < n; i++ {
		f := vt.Field(i)
		// Match the field selection in defs.DoResolveFields. A reset
		// clears the entire destination, but must not clear or reuse
		// objects reached only through fields absent from the schema.
		if f.Anonymous || f.PkgPath != "" {
			continue
		}
		if _, ok := f.Tag.Lookup("frugal"); !ok {
			if _, ok := f.Tag.Lookup("thrift"); !ok {
				continue
			}
		}
		ft := f.Type
		switch ft.Kind() {
		case reflect.Map:
			mi := buildReuseMapInfoLocked(ft)
			plan.fields = append(plan.fields, reuseField{
				offset:  f.Offset,
				kind:    reuseFieldMap,
				ft:      ft,
				mapInfo: mi,
			})
		case reflect.Slice:
			elem := ft.Elem()
			if isUnnamedPrimSliceElem(elem) {
				continue // bump-allocated from noscanSlab; not popped from stash
			}
			rf := reuseField{
				offset:   f.Offset,
				kind:     reuseFieldSlice,
				ft:       ft,
				elemKey:  rtypeKey(elem),
				elemSize: elem.Size(),
			}
			switch {
			case elem.Kind() == reflect.String && elem.PkgPath() == "":
				rf.sliceKind = reuseSliceString
			case elem.Kind() == reflect.Slice && elem.Elem().Kind() == reflect.Uint8 && elem.PkgPath() == "" && elem.Elem().PkgPath() == "":
				rf.sliceKind = reuseSliceBinary
			case elem.Kind() == reflect.Slice:
				rf.row = buildMapRowLocked(ft, 0)
			case elem.Kind() == reflect.Pointer && elem.Elem().Kind() == reflect.Struct:
				rf.sliceKind = reuseSlicePtrStruct
				rf.subPlan = buildReusePlanLocked(elem.Elem())
			case elem.Kind() == reflect.Struct:
				rf.sliceKind = reuseSliceStruct
				rf.subPlan = buildReusePlanLocked(elem)
			case elem.Kind() == reflect.Map:
				rf.sliceKind = reuseSliceMap
				rf.mapInfo = buildReuseMapInfoLocked(elem)
			case isNoscanType(elem):
				rf.sliceKind = reuseSliceNoscan
			default:
				rf.sliceKind = reuseSliceGeneric
			}
			plan.fields = append(plan.fields, rf)
		case reflect.Pointer:
			if ft.Elem().Kind() == reflect.Struct {
				sub := buildReusePlanLocked(ft.Elem())
				plan.fields = append(plan.fields, reuseField{
					offset:  f.Offset,
					kind:    reuseFieldPtrStruct,
					ft:      ft.Elem(),
					subPlan: sub,
				})
			}
		case reflect.Struct:
			sub := buildReusePlanLocked(ft)
			if sub.hasContainers || len(sub.fields) > 0 {
				plan.fields = append(plan.fields, reuseField{
					offset:  f.Offset,
					kind:    reuseFieldInlineStruct,
					ft:      ft,
					subPlan: sub,
				})
			}
		}
	}
	plan.hasContainers = len(plan.fields) > 0
	plan.leafRows = hasLeafRows(plan)
	return plan
}

// --- Phase 1: Harvest & Zero ---

func clearAndPushStrSlice(v []string, stash *reuseStash) {
	if stash.totalSlices >= maxStashSlices {
		return
	}
	c := cap(v)
	if c <= 0 {
		return
	}
	data := unsafe.Pointer(unsafe.SliceData(v))
	if data == nil || !stash.markSeen(data) || !stash.reserve(data, c, unsafe.Sizeof("")) {
		return
	}
	clearSlice(v)
	stash.pushSlice(stringElemKey, data, c)
}

//go:noinline
func clearSimpleMap(kind reuseMapKind, raw unsafe.Pointer) {
	switch kind {
	case reuseMapStrStr:
		clearMap(*(*map[string]string)(unsafe.Pointer(&raw)))
	case reuseMapStrI64:
		clearMap(*(*map[string]int64)(unsafe.Pointer(&raw)))
	case reuseMapStrI32:
		clearMap(*(*map[string]int32)(unsafe.Pointer(&raw)))
	case reuseMapStrBool:
		clearMap(*(*map[string]bool)(unsafe.Pointer(&raw)))
	case reuseMapStrF64:
		clearMap(*(*map[string]float64)(unsafe.Pointer(&raw)))
	case reuseMapStrBin:
		clearMap(*(*map[string][]byte)(unsafe.Pointer(&raw)))
	case reuseMapI64Str:
		clearMap(*(*map[int64]string)(unsafe.Pointer(&raw)))
	case reuseMapI64I64:
		clearMap(*(*map[int64]int64)(unsafe.Pointer(&raw)))
	case reuseMapI64I32:
		clearMap(*(*map[int64]int32)(unsafe.Pointer(&raw)))
	case reuseMapI64I16:
		clearMap(*(*map[int64]int16)(unsafe.Pointer(&raw)))
	case reuseMapI64Bool:
		clearMap(*(*map[int64]bool)(unsafe.Pointer(&raw)))
	case reuseMapI64F64:
		clearMap(*(*map[int64]float64)(unsafe.Pointer(&raw)))
	case reuseMapI64Bin:
		clearMap(*(*map[int64][]byte)(unsafe.Pointer(&raw)))
	case reuseMapI32Str:
		clearMap(*(*map[int32]string)(unsafe.Pointer(&raw)))
	case reuseMapI32I32:
		clearMap(*(*map[int32]int32)(unsafe.Pointer(&raw)))
	case reuseMapI32I64:
		clearMap(*(*map[int32]int64)(unsafe.Pointer(&raw)))
	case reuseMapI32Bool:
		clearMap(*(*map[int32]bool)(unsafe.Pointer(&raw)))
	case reuseMapI32F64:
		clearMap(*(*map[int32]float64)(unsafe.Pointer(&raw)))
	case reuseMapI32Bin:
		clearMap(*(*map[int32][]byte)(unsafe.Pointer(&raw)))
	case reuseMapI16Str:
		clearMap(*(*map[int16]string)(unsafe.Pointer(&raw)))
	case reuseMapI8Str:
		clearMap(*(*map[int8]string)(unsafe.Pointer(&raw)))
	case reuseMapStrListI64:
		clearMap(*(*map[string][]int64)(unsafe.Pointer(&raw)))
	case reuseMapStrListI32:
		clearMap(*(*map[string][]int32)(unsafe.Pointer(&raw)))
	case reuseMapI64ListI64:
		clearMap(*(*map[int64][]int64)(unsafe.Pointer(&raw)))
	case reuseMapI64ListI32:
		clearMap(*(*map[int64][]int32)(unsafe.Pointer(&raw)))
	}
}

func harvestMap(mi *reuseMapInfo, raw unsafe.Pointer, stash *reuseStash, depth int) {
	if raw == nil || !stash.markSeen(raw) {
		return
	}
	keepMap := stash.totalMaps < maxStashMaps
	switch mi.kind {
	case reuseMapI32Rows:
		m := *(*map[int32][]map[string]string)(unsafe.Pointer(&raw))
		// The map temporarily owns all its rows. Reserve one slot for the
		// outer map before considering the inner maps, even at saturation.
		if keepMap {
			stash.pushMap(mi.rtKey, raw)
		}
		if !stash.skipRows && stash.renewGroup != renewEveryGroup && depth+1 < maxHarvestDepth {
			visits := 0
			for _, row := range m {
				if visits >= maxStashSlices || stash.totalSlices >= maxStashSlices {
					break
				}
				visits++
				mi.row.harvest(stash, unsafe.Pointer(unsafe.SliceData(row)), len(row), cap(row), depth+1)
			}
		}
		if keepMap {
			clearMap(m)
		}
		return
	case reuseMapStrListStr:
		m := *(*map[string][]string)(unsafe.Pointer(&raw))
		if stash.totalSlices < maxStashSlices {
			for _, v := range m {
				clearAndPushStrSlice(v, stash)
			}
		}
		if keepMap {
			clearMap(m)
		}
	case reuseMapI64ListStr:
		m := *(*map[int64][]string)(unsafe.Pointer(&raw))
		if stash.totalSlices < maxStashSlices {
			for _, v := range m {
				clearAndPushStrSlice(v, stash)
			}
		}
		if keepMap {
			clearMap(m)
		}
	case reuseMapI32ListStr:
		m := *(*map[int32][]string)(unsafe.Pointer(&raw))
		if stash.totalSlices < maxStashSlices {
			for _, v := range m {
				clearAndPushStrSlice(v, stash)
			}
		}
		if keepMap {
			clearMap(m)
		}
	case reuseMapI64Ptr:
		m := *(*map[int64]unsafe.Pointer)(unsafe.Pointer(&raw))
		if mi.vPtrPlan != nil && (mi.vPtrPlan.hasContainers || (len(m) <= 8 && stash.totalStructs < maxStashStructs)) {
			for _, vp := range m {
				if vp != nil {
					harvestPtrStruct(mi.vPtrPlan, vp, stash, depth+1)
				}
			}
		} else if mi.vMapInfo != nil && depth < maxHarvestDepth {
			for _, vp := range m {
				if vp != nil {
					harvestMap(mi.vMapInfo, vp, stash, depth+1)
				}
			}
		}
		if keepMap {
			clearMap(m)
		}
	case reuseMapI32Ptr:
		m := *(*map[int32]unsafe.Pointer)(unsafe.Pointer(&raw))
		if mi.vPtrPlan != nil && (mi.vPtrPlan.hasContainers || (len(m) <= 8 && stash.totalStructs < maxStashStructs)) {
			for _, vp := range m {
				if vp != nil {
					harvestPtrStruct(mi.vPtrPlan, vp, stash, depth+1)
				}
			}
		} else if mi.vMapInfo != nil && depth < maxHarvestDepth {
			for _, vp := range m {
				if vp != nil {
					harvestMap(mi.vMapInfo, vp, stash, depth+1)
				}
			}
		}
		if keepMap {
			clearMap(m)
		}
	case reuseMapStrPtr:
		m := *(*map[string]unsafe.Pointer)(unsafe.Pointer(&raw))
		if mi.vPtrPlan != nil && (mi.vPtrPlan.hasContainers || (len(m) <= 8 && stash.totalStructs < maxStashStructs)) {
			for _, vp := range m {
				if vp != nil {
					harvestPtrStruct(mi.vPtrPlan, vp, stash, depth+1)
				}
			}
		} else if mi.vMapInfo != nil && depth < maxHarvestDepth {
			for _, vp := range m {
				if vp != nil {
					harvestMap(mi.vMapInfo, vp, stash, depth+1)
				}
			}
		}
		if keepMap {
			clearMap(m)
		}
	case reuseMapGeneric:
		var mv reflect.Value
		if !stash.mapIterBusy {
			stash.tmpPtr = raw
			mv = reflect.NewAt(mi.rt, unsafe.Pointer(&stash.tmpPtr)).Elem()
		} else {
			tmp := raw
			mv = reflect.NewAt(mi.rt, unsafe.Pointer(&tmp)).Elem()
		}
		mlen := mv.Len()
		harvestK := mi.kPtrPlan != nil && (mi.kPtrPlan.hasContainers || (mlen <= 8 && stash.totalStructs < maxStashStructs))
		harvestV := mi.vPtrPlan != nil && (mi.vPtrPlan.hasContainers || (mlen <= 8 && stash.totalStructs < maxStashStructs))
		harvestVM := mi.vMapInfo != nil && depth < maxHarvestDepth
		if harvestK || harvestV || harvestVM {
			var iter *reflect.MapIter
			useOwned := !stash.mapIterBusy
			if useOwned {
				stash.mapIterBusy = true
				stash.mapIter.Reset(mv)
				iter = &stash.mapIter
			} else {
				iter = mv.MapRange()
			}
			for iter.Next() {
				if harvestK {
					if kp := iter.Key().UnsafePointer(); kp != nil {
						harvestPtrStruct(mi.kPtrPlan, kp, stash, depth+1)
					}
				}
				if harvestV {
					if vp := iter.Value().UnsafePointer(); vp != nil {
						harvestPtrStruct(mi.vPtrPlan, vp, stash, depth+1)
					}
				} else if harvestVM {
					if vp := iter.Value().UnsafePointer(); vp != nil {
						harvestMap(mi.vMapInfo, vp, stash, depth+1)
					}
				}
			}
			if useOwned {
				stash.mapIter.Reset(reflect.Value{})
				stash.mapIterBusy = false
				stash.tmpPtr = raw
			}
		}
		if keepMap {
			keepMap = clearReflectMap(mv)
		}
		if !stash.mapIterBusy {
			stash.tmpPtr = nil
		}
	default:
		if !keepMap {
			return
		}
		clearSimpleMap(mi.kind, raw)
	}
	if keepMap {
		stash.pushMap(mi.rtKey, raw)
	}
}

func zeroStruct(plan *reusePlan, ptr unsafe.Pointer) {
	if plan.isNoscan {
		if plan.size > 0 {
			clearSlice(unsafe.Slice((*byte)(ptr), plan.size))
		}
		return
	}
	reflect.NewAt(plan.vt, ptr).Elem().SetZero()
}

func harvestPtrStruct(plan *reusePlan, ptr unsafe.Pointer, stash *reuseStash, depth int) {
	if ptr == nil || !stash.markSeen(ptr) || (stash.trackStructRanges && !stash.reserve(ptr, 1, plan.size)) {
		return
	}
	if depth < maxHarvestDepth && plan.hasContainers {
		harvestFields(plan, ptr, stash, depth)
	}
	if stash.totalStructs < maxStashStructs {
		zeroStruct(plan, ptr)
		stash.pushStruct(plan.rtKey, ptr)
	}
}

// A pointer list can refer into a single allocation. Even one borrowed
// element then keeps the references in its rejected siblings live. Only
// clear a rejected element for a leaf without any child structs. A nested
// or recursive type could alias an ancestor still being harvested.
func isStringContainerLeaf(plan *reusePlan) bool {
	if !plan.hasContainers || plan.trackStructRanges {
		return false
	}
	for i := range plan.fields {
		f := &plan.fields[i]
		switch f.kind {
		case reuseFieldSlice:
			if f.ft != reflect.TypeOf([]string(nil)) {
				return false
			}
		case reuseFieldMap:
			if f.ft != reflect.TypeOf(map[string]string(nil)) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func harvestFields(plan *reusePlan, base unsafe.Pointer, stash *reuseStash, depth int) {
	for i := range plan.fields {
		f := &plan.fields[i]
		fieldPtr := unsafe.Add(base, f.offset)
		switch f.kind {
		case reuseFieldMap:
			raw := *(*unsafe.Pointer)(fieldPtr)
			if raw != nil {
				harvestMap(f.mapInfo, raw, stash, depth)
			}
		case reuseFieldSlice:
			hdr := (*sliceHeader)(fieldPtr)
			if f.row != nil && !stash.skipRows {
				if stash.renewGroup != renewEveryGroup {
					f.row.harvest(stash, hdr.data, hdr.len, hdr.cap, depth)
				}
				continue
			}
			if hdr.cap <= 0 || hdr.data == nil || !stash.markSeen(hdr.data) {
				continue
			}
			keepSlice := stash.totalSlices < maxStashSlices && stash.reserve(hdr.data, hdr.cap, f.elemSize)
			// Reserve the full capacity before descending. A nested slice
			// can start inside this range, even past the parent's length.
			// Nothing is popped until the entire harvest is complete.
			if keepSlice {
				stash.pushSlice(f.elemKey, hdr.data, hdr.cap)
			}
			switch f.sliceKind {
			case reuseSliceNoscan:
				// Noscan elements contain 0 GC pointers and ExitAllocSlice overwrites [0:cnt].
			case reuseSliceString:
				if !keepSlice {
					continue
				}
				if hdr.len > 0 {
					clearSlice(unsafe.Slice((*string)(hdr.data), hdr.len))
				}
			case reuseSliceBinary:
				if !keepSlice {
					continue
				}
				if hdr.len > 0 {
					clearSlice(unsafe.Slice((*[]byte)(hdr.data), hdr.len))
				}
			case reuseSlicePtrStruct:
				if hdr.len > 0 {
					s := unsafe.Slice((*unsafe.Pointer)(hdr.data), hdr.len)
					if f.subPlan.hasContainers || stash.totalStructs < maxStashStructs {
						for _, p := range s {
							if p != nil {
								before := stash.totalStructs
								harvestPtrStruct(f.subPlan, p, stash, depth+1)
								// The bounded address table may be full or the
								// stash may have reached maxStashStructs. Do not
								// admit the pointer or change the lookup order.
								// Repeated pointers are already zero at this point.
								if stash.totalStructs == before && !stash.trackStructRanges && isStringContainerLeaf(f.subPlan) {
									zeroStruct(f.subPlan, p)
								}
							}
						}
					}
					if keepSlice {
						clearSlice(s)
					}
				}
			case reuseSliceStruct:
				sv := reflect.NewAt(f.ft, fieldPtr).Elem().Slice(0, hdr.cap)
				if keepSlice {
					for j := 0; j < hdr.cap; j++ {
						ev := sv.Index(j)
						if j < hdr.len && depth < maxHarvestDepth && f.subPlan.hasContainers {
							harvestFields(f.subPlan, unsafe.Pointer(ev.UnsafeAddr()), stash, depth+1)
						}
						ev.SetZero()
					}
				} else if depth < maxHarvestDepth && f.subPlan.hasContainers {
					for j := 0; j < hdr.len; j++ {
						harvestFields(f.subPlan, unsafe.Pointer(sv.Index(j).UnsafeAddr()), stash, depth+1)
					}
				}
			case reuseSliceMap:
				if hdr.len > 0 {
					s := unsafe.Slice((*unsafe.Pointer)(hdr.data), hdr.len)
					for _, raw := range s {
						if raw != nil && depth < maxHarvestDepth {
							harvestMap(f.mapInfo, raw, stash, depth+1)
						}
					}
					if keepSlice {
						clearSlice(s)
					}
				}
			default:
				if !keepSlice {
					continue
				}
				if hdr.len > 0 {
					sv := reflect.NewAt(f.ft, fieldPtr).Elem()
					for j := 0; j < hdr.len; j++ {
						sv.Index(j).SetZero()
					}
				}
			}
		case reuseFieldPtrStruct:
			subPtr := *(*unsafe.Pointer)(fieldPtr)
			if subPtr != nil {
				harvestPtrStruct(f.subPlan, subPtr, stash, depth+1)
			}
		case reuseFieldInlineStruct:
			if depth < maxHarvestDepth {
				harvestFields(f.subPlan, fieldPtr, stash, depth+1)
			}
		}
	}
}

func harvestAndZeroRoot(plan *reusePlan, root unsafe.Pointer, stash *reuseStash, inputSize int) {
	stash.markRoot(root, inputSize)
	stash.trackStructRanges = plan.trackStructRanges
	stash.skipRows = plan.skipRows
	stash.leafRows = plan.leafRows
	if plan.leafRows {
		harvestLeafField(&plan.fields[0], root, stash)
		zeroStruct(plan, root)
		return
	}

	if !stash.trackStructRanges || stash.reserve(root, 1, plan.size) {
		harvestFields(plan, root, stash, 0)
	}
	zeroStruct(plan, root)
}

// ReusableDecoder is a stateful decoder owning a reusable byte arena,
// container stash, and decode context buffer.
type ReusableDecoder struct {
	slab  noscanSlab
	ctx   decCtxBuf
	stash reuseStash
}

// NewReusableDecoder creates a new ReusableDecoder with an initial 4 KiB arena.
func NewReusableDecoder() *ReusableDecoder {
	return &ReusableDecoder{
		slab: noscanSlab{
			buf:      make([]byte, defaultSlabSize),
			reusable: true,
		},
	}
}

// Reset releases the internal byte arena, string slot buffer, stash, and context buffers.
func (d *ReusableDecoder) Reset() {
	d.slab.buf = nil
	d.slab.pos = 0
	if d.slab.strPos > 0 {
		clearSlice(d.slab.strBuf[:d.slab.strPos])
	}
	d.slab.strBuf = nil
	d.slab.strPos = 0
	d.stash.reset()
	d.ctx = decCtxBuf{}
}

// DecodeObject deserializes buf into val (must be a non-nil pointer),
// recycling maps, slices, nested pointer sub-structs, and the internal byte arena
// while resetting every field absent from buf to its exact zero/default value.
func (d *ReusableDecoder) DecodeObject(buf []byte, val interface{}) (int, error) {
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

	if d.slab.buf == nil {
		d.slab.buf = make([]byte, defaultSlabSize)
		d.slab.reusable = true
	}
	d.slab.pos = 0
	if d.slab.strPos > 0 {
		clearSlice(d.slab.strBuf[:d.slab.strPos])
		d.slab.strPos = 0
	}

	plan := getReusePlan(prog)
	var stash *reuseStash
	if plan.hasContainers {
		d.stash.nextGen()
		stash = &d.stash
		harvestAndZeroRoot(plan, data, stash, len(buf))
	} else {
		zeroStruct(plan, data)
	}

	n, err := runDecode(prog, buf, data, &d.slab, &d.ctx, 0, stash)
	if stash != nil {
		stash.wipe()
	}
	runtime.KeepAlive(val)
	runtime.KeepAlive(buf)
	return n, err
}
