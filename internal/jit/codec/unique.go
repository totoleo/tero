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
	"hash/maphash"
	"math/bits"
	"unsafe"
)

const (
	uniqueKindBool int64 = iota
	uniqueKindI8
	uniqueKindI16
	uniqueKindI32
	uniqueKindI64
	uniqueKindString
	uniqueKindBinary
)

var hashSeed = maphash.MakeSeed()

// checkUnique returns true if the slice contains duplicate elements (zero go:linkname).
func checkUnique(kind int64, ptr uintptr, n int64) bool {
	if n <= 1 {
		return false
	}
	base := jitPtr(ptr)
	switch kind {
	case uniqueKindBool:
		if n > 2 {
			return true
		}
		s := unsafe.Slice((*bool)(base), n)
		return s[0] == s[1]
	case uniqueKindI8:
		if n > 256 {
			return true
		}
		var bm [4]uint64
		s := unsafe.Slice((*uint8)(base), n)
		for _, v := range s {
			w := v >> 6
			bit := uint64(1) << (v & 63)
			if bm[w]&bit != 0 {
				return true
			}
			bm[w] |= bit
		}
		return false
	case uniqueKindI16:
		if n > 65536 {
			return true
		}
		s := unsafe.Slice((*uint16)(base), n)
		if n <= 8 {
			return smallDuplicate(s)
		}
		return duplicate16(s)
	case uniqueKindI32:
		return duplicateOrdered(unsafe.Slice((*uint32)(base), n))
	case uniqueKindI64:
		// Preserve bitwise equality for double and the Go width of enums.
		return duplicateOrdered(unsafe.Slice((*uint64)(base), n))
	case uniqueKindString:
		return duplicateOrdered(unsafe.Slice((*string)(base), n))
	case uniqueKindBinary:
		s := unsafe.Slice((*[]byte)(base), n)
		if n <= 6 {
			for i := range s {
				for j := 0; j < i; j++ {
					if string(s[i]) == string(s[j]) {
						return true
					}
				}
			}
			return false
		}
		return duplicateIndexed(s)
	default:
		return false
	}
}

// Keep the 8 KiB bitmap off the stack of every other set operation.
func duplicate16(s []uint16) bool {
	var bm [1024]uint64
	for _, v := range s {
		w := v >> 6
		bit := uint64(1) << (v & 63)
		if bm[w]&bit != 0 {
			return true
		}
		bm[w] |= bit
	}
	return false
}

func smallDuplicate[T comparable](s []T) bool {
	for i, v := range s {
		for j := 0; j < i; j++ {
			if v == s[j] {
				return true
			}
		}
	}
	return false
}

func duplicateOrdered[T uint32 | uint64 | string](s []T) bool {
	if len(s) <= 8 {
		return smallDuplicate(s)
	}
	// A strictly increasing sequence is already a proof of uniqueness.
	// The original order and every element remain untouched.
	for i := 1; i < len(s); i++ {
		if s[i] == s[i-1] {
			return true
		}
		if s[i] < s[i-1] {
			return duplicateIndexed(s)
		}
	}
	return false
}

type setElement interface {
	uint32 | uint64 | string | []byte
}

// Store one-based indices, never copies of keys. A matching slot only
// identifies a candidate. Equality always uses the complete original key.
func duplicateIndexed[T setElement](s []T) bool {
	if len(s) > 65535 {
		return duplicateFallback(s)
	}
	var local [2048]uint16
	slots := local[:]
	if len(s) > len(local)/2 {
		slots = make([]uint16, 1<<bits.Len(uint(2*len(s)-1)))
	}
	// Bound the total work of linear probing, including adversarial keys.
	// On exhaustion, restart using Go's independently seeded map.
	budget := 2 * len(s)
	mask := uint64(len(slots) - 1)
	for i, v := range s {
		var h uint64
		switch x := any(v).(type) {
		case string:
			h = setTextHash(x)
		case []byte:
			h = setTextHash(x)
		case uint32:
			h = mixSetKey(uint64(x))
		case uint64:
			h = mixSetKey(x)
		}
		j := h & mask
		for slots[j] != 0 {
			prev := s[slots[j]-1]
			switch x := any(v).(type) {
			case string:
				if x == any(prev).(string) {
					return true
				}
			case []byte:
				if string(x) == string(any(prev).([]byte)) {
					return true
				}
			case uint32:
				if x == any(prev).(uint32) {
					return true
				}
			case uint64:
				if x == any(prev).(uint64) {
					return true
				}
			}
			budget--
			if budget == 0 {
				return duplicateFallback(s)
			}
			j = (j + 1) & mask
		}
		slots[j] = uint16(i + 1)
	}
	return false
}

func mixSetKey(v uint64) uint64 {
	// Use the high 17 bits of a Fibonacci hash. The largest table
	// has 2^17 slots, and no part of the hash is used for equality.
	return (v * 0x9e3779b97f4a7c15) >> 47
}

func setTextHash[T string | []byte](v T) uint64 {
	n := len(v)
	h := uint64(n)
	switch {
	case n > 16:
		if s, ok := any(v).(string); ok {
			return maphash.String(hashSeed, s)
		}
		return maphash.Bytes(hashSeed, any(v).([]byte))
	case n >= 8:
		h ^= binary.LittleEndian.Uint64([]byte(v[:8]))
		h ^= bits.RotateLeft64(binary.LittleEndian.Uint64([]byte(v[n-8:])), 29)
	case n >= 4:
		h ^= uint64(binary.LittleEndian.Uint32([]byte(v[:4])))<<32 | uint64(binary.LittleEndian.Uint32([]byte(v[n-4:])))
	case n > 0:
		h |= uint64(v[0])<<8 | uint64(v[n>>1])<<16 | uint64(v[n-1])<<24
	}
	return mixSetKey(h)
}

func duplicateFallback[T setElement](s []T) bool {
	switch keys := any(s).(type) {
	case []uint32:
		return duplicateMap(keys)
	case []uint64:
		return duplicateMap(keys)
	case []string:
		return duplicateMap(keys)
	case [][]byte:
		seen := make(map[string]struct{}, len(keys))
		for i, v := range keys {
			// The map is local to this synchronous check. No references
			// to the caller's mutable byte slices escape the operation.
			seen[unsafe.String(unsafe.SliceData(v), len(v))] = struct{}{}
			if len(seen) != i+1 {
				return true
			}
		}
	}
	return false
}

func duplicateMap[T comparable](s []T) bool {
	seen := make(map[T]struct{}, len(s))
	for i, v := range s {
		seen[v] = struct{}{}
		if len(seen) != i+1 {
			return true
		}
	}
	return false
}
