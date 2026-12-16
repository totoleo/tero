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
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudwego/frugal/internal/jit/vm"
	"github.com/stretchr/testify/require"
)

// Hand-built fields keep this independent of both the encoder and the
// generated required-field checks. The final ID is intentionally sparse.
func TestLargeRequiredMask(t *testing.T) {
	for _, count := range []int{256, 257, 320, 513, 1025} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			fields := make([]reflect.StructField, count)
			ids := make([]int, count)
			for i := range fields {
				id := i + 1
				if i == count-1 {
					id = 10005
				}
				ids[i] = id
				fields[i] = reflect.StructField{
					Name: fmt.Sprintf("F%d", id),
					Type: reflect.TypeOf(int64(0)),
					Tag:  reflect.StructTag(fmt.Sprintf("frugal:\"%d,required,i64\"", id)),
				}
			}
			typ := reflect.StructOf(fields)
			dst := reflect.New(typ)
			field := func(b []byte, id int, v uint64) []byte {
				b = append(b, 10, byte(id>>8), byte(id))
				return binary.BigEndian.AppendUint64(b, v)
			}
			wire := func(missing int) []byte {
				b := field(nil, 20001, 999)
				for i := count - 1; i >= 0; i-- {
					if i == missing {
						continue
					}
					b = field(b, ids[i], uint64(i+3))
				}
				if missing != 0 {
					b = field(b, ids[0], 4242)
				}
				return append(b, 0)
			}
			good := wire(-1)
			dec := NewReusableDecoder()
			for _, read := range []func([]byte, interface{}) (int, error){DecodeObject, dec.DecodeObject} {
				for _, i := range []int{0, 63, 64, 255, 256, count - 1} {
					if i >= count {
						continue
					}
					bad := wire(i)
					n, err := read(bad, dst.Interface())
					require.ErrorContains(t, err, fmt.Sprintf("missing required field %d for", ids[i]))
					require.Equal(t, len(bad), n)
					n, err = read(good, dst.Interface())
					require.NoError(t, err)
					require.Equal(t, len(good), n)
					require.Equal(t, int64(4242), dst.Elem().Field(0).Int())
					require.Equal(t, int64(count+2), dst.Elem().Field(count-1).Int())
				}
				_, err := read(good[:len(good)-1], dst.Interface())
				require.Error(t, err)
				runtime.GC()
				n, err := read(append(good, 42), dst.Interface())
				require.NoError(t, err)
				require.Equal(t, len(good), n)
			}
		})
	}
}

func TestDuplicateIndex(t *testing.T) {
	r := rand.New(rand.NewSource(716))
	for _, n := range []int{0, 1, 6, 7, 8, 9, 32, 257, 1024, 1025, 32768, 32769, 65535, 65536} {
		keys := make([]uint32, n)
		for i, k := range r.Perm(n) {
			keys[i] = uint32(k)
		}
		require.False(t, duplicateOrdered(keys), "n=%d", n)
		if n > 1 {
			keys[n-1] = keys[0]
			require.True(t, duplicateOrdered(keys), "n=%d", n)
		}
	}
	// Force more probes than the budget using distinct keys.
	var collide []uint64
	for x := uint64(0); len(collide) < 96; x++ {
		if mixSetKey(x)&2047 == 0 {
			collide = append(collide, x)
		}
	}
	require.False(t, duplicateIndexed(collide))
	collide[len(collide)-1] = collide[0]
	require.True(t, duplicateIndexed(collide))

	for _, n := range []int{9, 128, 1025, 65536} {
		text := make([]string, n)
		bins := make([][]byte, n)
		for i := range text {
			text[i] = fmt.Sprintf("%s%d%s", strings.Repeat("p", i%19), i, strings.Repeat("s", i%11))
			bins[i] = []byte(text[i])
		}
		require.False(t, duplicateOrdered(text))
		require.False(t, duplicateIndexed(bins))
		text[n-1] = strings.Clone(text[0])
		bins[n-1] = bytes.Clone(bins[0])
		require.True(t, duplicateOrdered(text))
		require.True(t, duplicateIndexed(bins))
		bins[0], bins[n-1] = nil, []byte{}
		require.True(t, duplicateIndexed(bins))
	}
}

type bulkPayload struct {
	Labels []string `frugal:"1,default,list<string>"`
	Data   [][]byte `frugal:"2,default,list<binary>"`
	After  int32    `frugal:"3,required,i32"`
}

func TestBulkSequence(t *testing.T) {
	// Include lengths on both sides of every copy and scheduler boundary.
	for _, count := range []int{0, 1, 2, 3, 7, 15, 16, 257, vm.DefaultLoopBudget - 1, vm.DefaultLoopBudget, vm.DefaultLoopBudget + 1, 4 * vm.DefaultLoopBudget} {
		v := &bulkPayload{Labels: make([]string, count), Data: make([][]byte, count), After: -93}
		for i := range v.Data {
			n := (i * 7) % 65
			v.Data[i] = bytes.Repeat([]byte{byte(i)}, n)
			v.Labels[i] = strings.Repeat("t", n)
		}
		wire, err := AppendObject(nil, v)
		require.NoError(t, err)
		require.Equal(t, len(wire), EncodedSize(v))
		// A non-nil writer forces the ordinary loop, even with short elements.
		w := &leafWriter{}
		dst := make([]byte, len(wire))
		n, err := EncodeObject(dst, w, v)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Zero(t, w.calls)
		require.Equal(t, dst, wire)
		var out bulkPayload
		n, err = DecodeObject(wire, &out)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.True(t, reflect.DeepEqual(v, &out), "count=%d", count)
	}
}

type bulkWriter struct {
	calls  int
	remain int
	fail   error
}

func (w *bulkWriter) WriteDirect(b []byte, remain int) error {
	w.calls++
	w.remain = remain
	return w.fail
}

func TestBulkShortBuffersAndWriter(t *testing.T) {
	for _, values := range [][]string{
		{"", "abcdef", "bc", ""},
		{"a", "a", "", "0123456789abcdef", "xyz"},
		{strings.Repeat("q", 31), strings.Repeat("q", 32), strings.Repeat("r", 33)},
	} {
		v := &bulkPayload{Labels: values, Data: [][]byte{nil, {1, 2, 3}, {}, bytes.Repeat([]byte("b"), 256)}, After: 17}
		size := EncodedSize(v)
		for i := 1; i <= size; i++ {
			slow := bytes.Repeat([]byte{0xcd}, size+8)
			fast := bytes.Clone(slow)
			n1, err1 := EncodeObject(slow[:i], &leafWriter{}, v)
			n2, err2 := EncodeObject(fast[:i], nil, v)
			require.Equal(t, n1, n2, "limit %d", i)
			require.Equal(t, err1, err2, "limit %d", i)
			require.Equal(t, slow, fast, "limit %d", i)
		}
	}
	v := &bulkPayload{Labels: []string{"", strings.Repeat("x", 4095)}, Data: [][]byte{{1}, bytes.Repeat([]byte("a"), 4096)}}
	dst := make([]byte, EncodedSize(v))
	w := &bulkWriter{}
	n, err := EncodeObject(dst, w, v)
	require.NoError(t, err)
	require.Equal(t, len(dst), n)
	require.Equal(t, 1, w.calls)
	require.Equal(t, 8, w.remain)
	w.fail = errors.New("stop at direct write")
	n, err = EncodeObject(dst, w, v)
	require.ErrorIs(t, err, w.fail)
	require.Equal(t, len(dst)-4096-8, n)
}

func TestBulkBinaryLeaf(t *testing.T) {
	type value struct {
		Raw []byte `frugal:"1,default,binary"`
		ID  int32  `frugal:"2,required,i32"`
	}
	type borrowed struct {
		Raw []byte `frugal:"1,default,binary,nocopy"`
		ID  int32  `frugal:"2,required,i32"`
	}
	for _, n := range []int{0, 1, 7, 33, 2048, 2049, 4096, 4097} {
		v := value{bytes.Repeat([]byte{0x2c}, n), -8}
		wire, err := AppendObject(nil, &v)
		require.NoError(t, err)
		var owned value
		var view borrowed
		read, err := DecodeObject(wire, &owned)
		require.NoError(t, err)
		require.Equal(t, len(wire), read)
		_, err = DecodeObject(wire, &view)
		require.NoError(t, err)
		if n > 0 {
			wire[7] = 0x65
			require.Equal(t, byte(0x65), view.Raw[0])
		}
		require.Equal(t, v, owned)
		require.Equal(t, n, cap(owned.Raw))
		for _, cut := range []int{2, 5, len(wire) - 2, len(wire) - 1} {
			_, err = DecodeObject(wire[:cut], new(value))
			require.Error(t, err)
		}
	}
}

type bulkDefaults struct {
	Code int32 `frugal:"1,default,i32"`
}

func (d *bulkDefaults) InitDefault() { d.Code = 73 }

func TestBulkStop(t *testing.T) {
	type maybe struct {
		V *int64 `frugal:"1,optional,i64"`
	}
	type required struct {
		V int32 `frugal:"1,required,i32"`
	}
	v := int64(10)
	dst := maybe{&v}
	n, err := DecodeObject([]byte{0, 1, 2}, &dst)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Same(t, &v, dst.V)
	d := NewReusableDecoder()
	n, err = d.DecodeObject([]byte{0, 1, 2}, &dst)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Nil(t, dst.V)
	for _, read := range []func([]byte, interface{}) (int, error){DecodeObject, d.DecodeObject} {
		var got bulkDefaults
		_, err = read([]byte{0}, &got)
		require.NoError(t, err)
		require.Equal(t, int32(73), got.Code)
		_, err = read(nil, &dst)
		require.Error(t, err)
		_, err = read([]byte{0}, new(required))
		require.ErrorContains(t, err, "missing required field 1")
		n, err = read([]byte{3, 0, 99, 42, 0}, &dst)
		require.NoError(t, err)
		require.Equal(t, 5, n)
	}
}
