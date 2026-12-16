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
	"runtime"
	"testing"
	"unsafe"

	"github.com/cloudwego/frugal/internal/jit/vm"
	"github.com/cloudwego/frugal/internal/opts"
	"github.com/stretchr/testify/require"
)

type leafRecord struct {
	Count  int16    `frugal:"1,required,i16"`
	Status testEnum `frugal:"258,required,testEnum"`
	Active bool     `frugal:"1025,default,bool"`
}

type leafDefaults struct {
	ID   int64 `frugal:"1,default,i64"`
	Code int32 `frugal:"2,default,i32"`
}

func (d *leafDefaults) InitDefault() { d.Code = 42 }

func TestScalarLeafGuards(t *testing.T) {
	o := opts.GetDefaultOptions()
	for _, typ := range []reflect.Type{
		reflect.TypeOf(leafDefaults{}),
		reflect.TypeOf((*leafRecord)(nil)),
	} {
		ir, _, err := compileDecoderIR(typ, o)
		require.NoError(t, err)
		require.Empty(t, ir.leafFields, "%v", typ)
	}
}

func TestScalarLeaf(t *testing.T) {
	typ := reflect.TypeOf(leafRecord{})
	o := opts.GetDefaultOptions()
	_, err := PretouchDecoder(typ, o)
	require.NoError(t, err)
	prog, err := resolveDecoder(rtypeKey(typ), typ, o)
	require.NoError(t, err)
	wire := []byte{
		6, 0, 1, 0xff, 0xfe,
		8, 1, 2, 0xff, 0xff, 0xff, 0xf9,
		2, 4, 1, 1, 0,
	}
	expected := leafRecord{-2, -7, true}
	_, err = PretouchEncoder(typ, o)
	require.NoError(t, err)
	enc, err := resolveEncoder(rtypeKey(typ), typ, o)
	require.NoError(t, err)
	if runtime.GOARCH == "amd64" {
		require.NotZero(t, enc.leafPC)
	}
	for _, src := range []interface{}{expected, &expected} {
		require.Equal(t, len(wire), EncodedSize(src))
		for size := 0; size <= len(wire); size++ {
			buf := bytes.Repeat([]byte{0xfe}, len(wire)+1)
			n, err := EncodeObject(buf[:size], nil, src)
			if size < len(wire) {
				require.ErrorIs(t, err, errNoMem)
			} else {
				require.NoError(t, err)
				require.Equal(t, len(wire), n)
				require.Equal(t, wire, buf[:size])
			}
			require.Equal(t, byte(0xfe), buf[size])
		}
	}
	if runtime.GOARCH == "amd64" {
		require.NotZero(t, prog.leaf.pc)
		require.Equal(t, len(wire), prog.leaf.minSize)
		for _, off := range []int{0, 1, 2, 5, 6, 7, 12, 13, 14, 16} {
			bad := append([]byte(nil), wire...)
			bad[off] ^= 1
			before := leafRecord{77, 10, false}
			dst := before
			args := [2]unsafe.Pointer{unsafe.Pointer(&bad[0]), unsafe.Pointer(&dst)}
			require.NotEqual(t, vm.ExitDone, vm.Enter(prog.leaf.pc, unsafe.Pointer(&args)))
			require.Equal(t, before, dst, "offset %d", off)
		}
	}
	var dst leafRecord
	n, err := DecodeObject(append(wire, wire...), &dst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, expected, dst)
	// Duplicated field after the canonical prefix invalidates STOP.
	duplicate := append(wire[:len(wire)-1:len(wire)-1], 6, 0, 1, 0, 42, 0)
	n, err = DecodeObject(duplicate, &dst)
	require.NoError(t, err)
	require.Equal(t, len(duplicate), n)
	require.Equal(t, int16(42), dst.Count)
	missing := append([]byte(nil), wire...)
	missing[7]++ // unknown ID in place of required 258
	_, err = DecodeObject(missing, &dst)
	require.ErrorContains(t, err, "missing required field 258")
}

type stringLeafRecord struct {
	ID    int16    `frugal:"1,required,i16"`
	Label string   `frugal:"3,required,string"`
	Kind  testEnum `frugal:"300,default,testEnum"`
	Flag  bool     `frugal:"301,default,bool"`
}

func TestSingleStringLeaf(t *testing.T) {
	typ := reflect.TypeOf(stringLeafRecord{})
	p, err := resolveDecoder(rtypeKey(typ), typ, opts.GetDefaultOptions())
	require.NoError(t, err)
	if runtime.GOARCH == "amd64" {
		require.NotZero(t, p.leaf.pc)
		require.Equal(t, 8, p.leaf.lenOff)
	}
	for _, text := range []string{"", "abc\x00def", string(bytes.Repeat([]byte("abc"), 1500))} {
		v := stringLeafRecord{-5, text, -7, true}
		wire, err := AppendObject(nil, &v)
		require.NoError(t, err)
		var out stringLeafRecord
		n, err := DecodeObject(append(wire, 0), &out)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Equal(t, v, out)
		if p.leaf.pc != 0 {
			for _, off := range []int{0, 1, 2, 5, 6, 7, 8, len(wire) - 5, len(wire) - 1} {
				bad := append([]byte(nil), wire...)
				bad[off] ^= 0xff
				before := stringLeafRecord{1, "old", 2, false}
				dst := before
				require.Zero(t, p.leaf.try(bad, unsafe.Pointer(&dst), new(noscanSlab)))
				require.Equal(t, before, dst)
			}
		}
		for i := range wire {
			wire[i] = 0
		}
		require.Equal(t, v, out)
	}
	type alias struct {
		ID    int16  `frugal:"1,required,i16"`
		Label string `frugal:"3,required,string,nocopy"`
	}
	v := alias{1, "abc"}
	wire, err := AppendObject(nil, &v)
	require.NoError(t, err)
	var out alias
	_, err = DecodeObject(wire, &out)
	require.NoError(t, err)
	wire[len(wire)-2] = 'z'
	require.Equal(t, "abz", out.Label)
}

type leafWriter struct {
	calls int
	data  []byte
}

func (w *leafWriter) WriteDirect(b []byte, _ int) error {
	w.calls++
	w.data = b
	return nil
}

func TestWriteLeaf(t *testing.T) {
	type binaryFirst struct {
		Data []byte `frugal:"1,required,binary"`
		Num  int64  `frugal:"2,default,i64"`
	}
	type textLast struct {
		Text string `frugal:"3,default,string"`
		Num  int32  `frugal:"1,required,i32"`
	}
	for _, length := range []int{0, 1, 3, 8, 13, 16, 31, 32, 33, 255, 256, 4095, 4096, 8201} {
		data := bytes.Repeat([]byte{0xb5}, length)
		for _, src := range []interface{}{
			&stringLeafRecord{-2, string(data), -7, true},
			&binaryFirst{data, -8},
			&textLast{string(data), -1},
		} {
			typ := reflect.TypeOf(src).Elem()
			prog, err := resolveEncoder(rtypeKey(typ), typ, opts.GetDefaultOptions())
			require.NoError(t, err)
			if runtime.GOARCH == "amd64" {
				require.NotZero(t, prog.leafPC, "%v", typ)
			}
			// AppendObject uses the regular VM. Compare every output byte.
			wire, err := AppendObject(nil, src)
			require.NoError(t, err)
			require.Equal(t, EncodedSize(src), len(wire))
			for _, size := range []int{0, prog.flatBase - 1, len(wire) - 1, len(wire)} {
				buf := bytes.Repeat([]byte{0xcc}, len(wire)+1)
				n, err := EncodeObject(buf[:size], nil, src)
				if size < len(wire) {
					require.ErrorIs(t, err, errNoMem)
				} else {
					require.NoError(t, err)
					require.Equal(t, len(wire), n)
					require.Equal(t, wire, buf[:size])
				}
				require.Equal(t, byte(0xcc), buf[size])
			}
			w := new(leafWriter)
			_, err = EncodeObject(make([]byte, len(wire)), w, src)
			require.NoError(t, err)
			if length >= 4096 {
				require.Equal(t, 1, w.calls)
				require.Equal(t, data, w.data)
			} else {
				require.Zero(t, w.calls)
			}
		}
	}
}
