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
	"reflect"
	"unsafe"

	"github.com/cloudwego/frugal/internal/defs"
)

// Restrict this path to roots with one reusable container. No ordinary
// []*T field can observe a new child in its struct bucket. Inline structs
// and []T fields also stay on the general path with full range tracking.
func hasLeafRows(plan *reusePlan) bool {
	if plan.trackStructRanges || len(plan.fields) != 1 || plan.fields[0].kind != reuseFieldMap {
		return false
	}
	t := plan.fields[0].ft
	if t.PkgPath() != "" || t.Key().PkgPath() != "" || t.Elem().PkgPath() != "" ||
		t.Elem().Kind() != reflect.Slice || t.Elem().Elem().PkgPath() != "" || t.Elem().Elem().Kind() != reflect.Pointer {
		return false
	}
	switch t.Key().Kind() {
	case reflect.Int32, reflect.Int64, reflect.String:
	default:
		return false
	}
	child := t.Elem().Elem().Elem()
	if child.Kind() != reflect.Struct || child.Size() == 0 || child.NumField() > 32 ||
		reflect.PointerTo(child).Implements(reflect.TypeOf((*defs.DefaultInitializer)(nil)).Elem()) {
		return false
	}
	for i := 0; i < child.NumField(); i++ {
		f := child.Field(i)
		if f.PkgPath != "" || f.Anonymous {
			return false
		}
		switch f.Type.Kind() {
		case reflect.Bool, reflect.Int8, reflect.Uint8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Float64, reflect.String:
		default:
			return false
		}
	}
	return true
}

func harvestLeafField(f *reuseField, root unsafe.Pointer, s *reuseStash) {
	raw := *(*unsafe.Pointer)(unsafe.Add(root, f.offset))
	if raw == nil || !s.markSeen(raw) {
		return
	}
	key := f.mapInfo.rtKey
	switch f.ft.Key().Kind() {
	case reflect.Int32:
		harvestLeafRows[int32](raw, key, s)
	case reflect.Int64:
		harvestLeafRows[int64](raw, key, s)
	case reflect.String:
		harvestLeafRows[string](raw, key, s)
	}
	s.pushMap(key, raw)
}

// readPtrStructSlice uses this same one-word GC-scanned representation.
// Keep unique pointers inside their original slice, identified by the
// enclosing map type. The ordinary struct stash is never populated here.
func harvestLeafRows[K int32 | int64 | string](raw unsafe.Pointer, key uintptr, s *reuseStash) {
	m := *(*map[K][]unsafe.Pointer)(unsafe.Pointer(&raw))
	budget := maxStashStructs
	if len(m) <= maxStashSlices && s.renewGroup != renewEveryGroup {
		for _, row := range m {
			n := len(row)
			if n == 0 || n > budget || cap(row) > maxStashStructs {
				continue
			}
			data := unsafe.Pointer(unsafe.SliceData(row))
			// A retained row also owns its child pointers, which may point
			// inside unrelated large arrays supplied by the caller.
			if s.renewStorage(data) || !s.markSeen(data) || !s.reserve(data, cap(row), unsafe.Sizeof(data)) {
				continue
			}
			budget -= n
			for j, ptr := range row {
				if ptr != nil && !s.markSeen(ptr) {
					row[j] = nil
				}
			}
			// Do not read, zero or lend the hidden suffix of a subslice.
			s.pushSlice(key, data, n)
		}
	}
	clearMap(m)
}
