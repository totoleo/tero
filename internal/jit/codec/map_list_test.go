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
	"reflect"
	"testing"

	"github.com/cloudwego/frugal/internal/opts"
	"github.com/stretchr/testify/require"
)

type mapList struct {
	Rows []map[int32]int32 `frugal:"1,required,list<map<i32:i32>>"`
}

func TestMapListCursor(t *testing.T) {
	v := mapList{[]map[int32]int32{{1: 2}, {-3: 4}}}
	wire := []byte{
		15, 0, 1, 13, 0, 0, 0, 2,
		8, 8, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 2,
		8, 8, 0, 0, 0, 1, 255, 255, 255, 253, 0, 0, 0, 4,
		0,
	}
	require.Equal(t, len(wire), EncodedSize(&v))
	for cut := range wire {
		var dst mapList
		n, err := DecodeObject(wire[:cut], &dst)
		require.Error(t, err)
		require.LessOrEqual(t, n, cut)
		buf := bytes.Repeat([]byte{0xcc}, len(wire))
		n, err = EncodeObject(buf[:cut], nil, &v)
		require.ErrorIs(t, err, errNoMem)
		require.Equal(t, byte(0xcc), buf[cut])
		if cut >= 8 {
			require.Equal(t, 8+(cut-8)/14*14, n)
		}
	}
	for _, cut := range []int{22, 27, 28, 30, 35} {
		var dst mapList
		n, err := DecodeObject(wire[:cut], &dst)
		require.Error(t, err)
		if cut < 28 {
			require.Equal(t, 22, n)
		} else {
			require.Equal(t, 28, n)
		}
		require.Equal(t, []map[int32]int32{{1: 2}, nil}, dst.Rows)
	}
	got, err := AppendObject(nil, &v)
	require.NoError(t, err)
	require.Equal(t, wire, got)
	ir, _, err := compileEncoderIR(reflect.TypeOf(v), opts.GetDefaultOptions())
	require.NoError(t, err)
	ops := 0
	for _, in := range ir.ins {
		if in.op == eMapList {
			ops++
		}
	}
	require.Equal(t, 2, ops)
}
