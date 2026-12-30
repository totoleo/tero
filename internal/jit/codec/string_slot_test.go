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
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/cloudwego/frugal/internal/opts"
	"github.com/stretchr/testify/require"
)

type pointerText struct {
	First  *string `frugal:"1,optional,string"`
	Second *string `frugal:"2,optional,string"`
	Last   *string `frugal:"3,optional,string"`
}

func TestLargeStringSlotOwnership(t *testing.T) {
	typ := reflect.TypeOf(pointerText{})
	prog, err := resolveDecoder(rtypeKey(typ), typ, opts.GetDefaultOptions())
	require.NoError(t, err)
	for _, n := range []int{defaultSlabSize / 2, defaultSlabSize/2 + 1, 64 << 10} {
		first, second, last := "head", strings.Repeat("x", n), "tail"
		input := pointerText{&first, &second, &last}
		wire, err := AppendObject(nil, &input)
		require.NoError(t, err)
		// Start from a known header array so the retention check doesn't
		// depend on sync.Pool reuse or GC scheduling.
		slab := noscanSlab{buf: make([]byte, defaultSlabSize), strBuf: make([]string, defaultStrSlabLen)}
		var got pointerText
		used, err := runDecode(prog, wire, unsafe.Pointer(&got), &slab, &decCtxBuf{}, 0, nil)
		require.NoError(t, err)
		require.Equal(t, len(wire), used)
		for i := range wire {
			wire[i] = 0
		}
		runtime.GC()
		require.Equal(t, input, got)
		require.Same(t, &slab.strBuf[0], got.First)
		if n > defaultSlabSize/2 {
			require.Equal(t, 2, slab.strPos)
			require.Same(t, &slab.strBuf[1], got.Last)
			for i := range slab.strBuf {
				require.NotSame(t, &slab.strBuf[i], got.Second)
			}
		} else {
			require.Equal(t, 3, slab.strPos)
			require.Same(t, &slab.strBuf[1], got.Second)
		}
		*got.Second = "changed"
		require.Equal(t, first, *got.First)
		require.Equal(t, last, *got.Last)
	}
}
