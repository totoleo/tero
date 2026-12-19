//go:build (arm64 || amd64) && !race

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
	"encoding/binary"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
)

func stringRunWire(values ...string) []byte {
	var buf []byte
	for _, v := range values {
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(v)))
		buf = append(buf, v...)
	}
	return buf
}

func TestShortStringsCommit(t *testing.T) {
	const limit = defaultSlabSize / 2
	long := strings.Repeat("a", limit-3)
	s := noscanSlab{buf: make([]byte, 2*limit)}
	list := stringRunWire(long, "bc", "d")
	var values [3]string
	require.Equal(t, len(list), tryStringTriple(list, values[:], &s))
	require.Equal(t, limit, s.pos)
	pair := append([]byte{11, 11, 0, 0, 0, 2}, stringRunWire("k", long, "k", "z")...)
	recycled := make(map[string]string)
	stash := new(reuseStash)
	stash.pushMap(1, *(*unsafe.Pointer)(unsafe.Pointer(&recycled)))
	got, n := tryStringMapPair(pair, &s, stash, 1)
	require.Equal(t, len(pair), n)
	require.Equal(t, 2*limit, s.pos)
	require.Equal(t, 0, stash.totalMaps)
	for _, wire := range [][]byte{list, pair} {
		for j := range wire {
			wire[j] = 0
		}
	}
	runtime.GC()
	require.Equal(t, [3]string{long, "bc", "d"}, values)
	require.Equal(t, map[string]string{"k": "z"}, got)
	got["new"] = "value"
	require.Equal(t, "value", recycled["new"])
}

func TestShortStringsMiss(t *testing.T) {
	list := stringRunWire("a", "bb", "ccc")
	pair := append([]byte{11, 11, 0, 0, 0, 2}, stringRunWire("a", "bb", "ccc", "dddd")...)
	s := noscanSlab{buf: bytes.Repeat([]byte{0xcc}, 24), pos: 4}
	original := bytes.Clone(s.buf)
	old := make(map[string]string)
	stash := new(reuseStash)
	stash.pushMap(1, *(*unsafe.Pointer)(unsafe.Pointer(&old)))
	check := func(data []byte, isMap bool) {
		t.Helper()
		if isMap {
			got, n := tryStringMapPair(data, &s, stash, 1)
			require.Nil(t, got)
			require.Zero(t, n)
			require.Equal(t, 1, stash.totalMaps)
		} else {
			before := [3]string{"before", "any", "write"}
			dst := before
			require.Zero(t, tryStringTriple(data, dst[:], &s))
			require.Equal(t, before, dst)
		}
		require.Equal(t, 4, s.pos)
		require.Equal(t, original, s.buf)
	}
	for i := range list {
		check(list[:i], false)
	}
	for i := range pair {
		check(pair[:i], true)
	}
	for _, off := range []int{0, 5, 11, 18} {
		for _, bad := range []uint32{0, 0x80000000, 0xffffffff} {
			if off < 18 {
				b := bytes.Clone(list)
				binary.BigEndian.PutUint32(b[off:], bad)
				check(b, false)
			}
			b := bytes.Clone(pair)
			binary.BigEndian.PutUint32(b[6+off:], bad)
			check(b, true)
		}
	}
	for _, off := range []int{0, 1, 5} {
		b := bytes.Clone(pair)
		b[off]++
		check(b, true)
	}
	s.buf = s.buf[:9]
	original = original[:9]
	check(list, false)
	check(pair, true)
}
