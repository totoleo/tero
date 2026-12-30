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

package tests

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/cloudwego/frugal"
	"github.com/stretchr/testify/require"
)

type smallMapFrame struct {
	Attrs map[string]string `frugal:"303,optional,map<string:string>"`
}

// Keep order unconstrained, but require each live key exactly once. In
// particular, a deleted slot that used to hold "" must not be serialized.
func checkSmallMapWire(t *testing.T, wire []byte, want map[string]string) {
	t.Helper()
	buf := thrift.NewTMemoryBuffer()
	_, err := buf.Write(wire)
	require.NoError(t, err)
	p := thrift.NewTBinaryProtocolTransport(buf)
	_, err = p.ReadStructBegin()
	require.NoError(t, err)
	if want != nil {
		_, tag, id, err := p.ReadFieldBegin()
		require.NoError(t, err)
		require.EqualValues(t, thrift.MAP, tag)
		require.EqualValues(t, 303, id)
		k, v, n, err := p.ReadMapBegin()
		require.NoError(t, err)
		require.EqualValues(t, thrift.STRING, k)
		require.EqualValues(t, thrift.STRING, v)
		require.Equal(t, len(want), n)
		got := make(map[string]string, n)
		for i := 0; i < n; i++ {
			key, err := p.ReadString()
			require.NoError(t, err)
			value, err := p.ReadString()
			require.NoError(t, err)
			got[key] = value
		}
		require.Equal(t, want, got)
		require.NoError(t, p.ReadMapEnd())
		require.NoError(t, p.ReadFieldEnd())
	}
	_, tag, _, err := p.ReadFieldBegin()
	require.NoError(t, err)
	require.EqualValues(t, thrift.STOP, tag)
	require.NoError(t, p.ReadStructEnd())
	require.Zero(t, buf.Len())
}

func TestNativeSmallMapOccupancy(t *testing.T) {
	keys := []string{"", "\x00", "\xff", "k", "k\x00", "一", strings.Repeat("x", 33), "tail", "ninth"}
	check := func(m map[string]string) {
		t.Helper()
		src := &smallMapFrame{m}
		size := 1 // STOP
		var want map[string]string
		if m != nil {
			size += 9 // field and map headers
			want = make(map[string]string, len(m))
			for k, v := range m {
				want[k] = v
				size += 8 + len(k) + len(v)
			}
		}
		require.Equal(t, size, frugal.EncodedSize(src))
		dst := make([]byte, size)
		n, err := frugal.EncodeObject(dst, nil, src)
		require.NoError(t, err)
		require.Equal(t, size, n)
		checkSmallMapWire(t, dst, want)
		appended, err := frugal.AppendObject([]byte{0xfe}, src)
		require.NoError(t, err)
		require.Len(t, appended, size+1)
		require.Equal(t, byte(0xfe), appended[0])
		checkSmallMapWire(t, appended[1:], want)
		require.Equal(t, want, src.Attrs)
	}
	check(nil)
	m := map[string]string{"a": "one", "b": "two"}
	check(m)
	m["a"] = "two"
	m["b"] = strings.Repeat("x", 4097)
	check(m)
	delete(m, "a")
	delete(m, "b")
	check(m)
	m[""] = ""
	check(m)
	for mask := 0; mask < 256; mask++ {
		m := make(map[string]string)
		for i, k := range keys[:8] {
			m[k] = strings.Repeat("v", i)
		}
		for i, k := range keys[:8] {
			if mask&(1<<i) == 0 {
				delete(m, k)
			}
		}
		check(m)
	}
	for _, hint := range []int{0, 64} {
		m := make(map[string]string, hint)
		for _, k := range keys {
			m[k] = "a"
		}
		check(m)
		for _, k := range keys[:7] {
			delete(m, k)
		}
		check(m)
		for k := range m {
			delete(m, k)
		}
		check(m)
		m["new"] = strings.Repeat("v", 4097)
		check(m)
	}
}

func TestNativeSmallMapShortBuffer(t *testing.T) {
	src := &smallMapFrame{map[string]string{"": "", "deleted": "old", "tail": "value"}}
	delete(src.Attrs, "deleted")
	n := frugal.EncodedSize(src)
	// Measure and write are separate calls. Equal wire length permits changing both keys and values.
	delete(src.Attrs, "tail")
	src.Attrs["new!"] = "other"
	for i := 0; i <= n; i++ {
		b := bytes.Repeat([]byte{0xcc}, n+2)
		wrote, err := frugal.EncodeObject(b[1:1+i:1+i], nil, src)
		require.Equal(t, byte(0xcc), b[0])
		require.Equal(t, bytes.Repeat([]byte{0xcc}, n+1-i), b[1+i:], "capacity %d", i)
		if i < n {
			require.Error(t, err, "capacity %d", i)
			require.True(t, wrote >= 0 && wrote <= i)
		} else {
			require.NoError(t, err)
			require.Equal(t, n, wrote)
			checkSmallMapWire(t, b[1:1+i], src.Attrs)
		}
	}
}

type smallMapWriter struct{ calls int }

func (w *smallMapWriter) WriteDirect(b []byte, remaining int) error {
	if len(b) != 4096 || remaining <= 0 {
		return fmt.Errorf("unexpected direct write of %d bytes, %d remaining", len(b), remaining)
	}
	w.calls++
	return nil
}

func TestNativeSmallMapSharedReads(t *testing.T) {
	type message struct {
		First *smallMapFrame   `frugal:"1,optional,smallMapFrame"`
		Body  []byte           `frugal:"2,default,binary"`
		Rows  []*smallMapFrame `frugal:"3,default,list<smallMapFrame>"`
		Tail  int32            `frugal:"4,required,i32"`
	}
	m := map[string]string{"same": "first", "x": "y"}
	shared := &smallMapFrame{m}
	large := make(map[string]string)
	for j := 0; j < 17; j++ {
		large[fmt.Sprint(j)] = "large"
	}
	src := &message{
		First: shared, Body: make([]byte, 4096),
		Rows: []*smallMapFrame{shared, {}, {large}, {map[string]string{}}, shared},
		Tail: -42,
	}
	for i := 0; i < 4; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			for j := 0; j < 8; j++ {
				size := frugal.EncodedSize(src)
				// The large zero-filled body can be sent to the writer directly.
				// The list and the trailing scalar still have to be written in place.
				dst := make([]byte, size)
				var n int
				var err error
				if j%2 == 0 {
					n, err = frugal.EncodeObject(dst, nil, src)
				} else {
					w := new(smallMapWriter)
					n, err = frugal.EncodeObject(dst, w, src)
					if os.Getenv("FRUGAL_CONTRACT_BACKEND") == "jit" {
						require.Equal(t, 1, w.calls)
					}
				}
				require.NoError(t, err)
				require.Equal(t, size, n)
				var got message
				n, err = frugal.DecodeObject(dst, &got)
				require.NoError(t, err)
				require.Equal(t, size, n)
				require.Equal(t, src, &got)
				got.Rows[0].Attrs["x"] = "changed"
				require.Equal(t, "y", got.Rows[len(got.Rows)-1].Attrs["x"])
				require.Equal(t, "y", m["x"])
			}
		})
	}
}
