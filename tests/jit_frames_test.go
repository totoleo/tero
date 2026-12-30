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
	"testing"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/cloudwego/frugal"
	freflect "github.com/cloudwego/frugal/internal/reflect"
	"github.com/cloudwego/frugal/tests/kitex_gen/baseline"
	"github.com/stretchr/testify/require"
)

// Kitex writes scalars before containers. Reading those frames also exercises
// the out-of-line field dispatch while the parent list is live.
func TestFrameInterop(t *testing.T) {
	a := &baseline.Simple{I64Field: -9, StringField: "one", BinaryField: []byte{0, 1, 255}, EnumField: baseline.Enums_ValueC}
	b := &baseline.Simple{ByteField: -3, StringField: "two", BinaryField: []byte{2}, DoubleField: 1.5}
	want := &baseline.Nesting{
		String_: "parent", ListSimple: []*baseline.Simple{a, b}, Double: 2.5, I32: 1, I64: -100,
		ListI32: []int32{-3, 0, 8}, MapStringString: map[string]string{"a": "1", "b": "2"},
		SimpleStruct: b, MapI32I64: map[int32]int64{42: 7}, ListString: []string{"a", "b", "c"},
		Binary: []byte{0, 128}, MapI64String: map[int64]string{1: "one"}, ListI64: []int64{7, -8},
		Byte: 99, MapStringSimple: map[string]*baseline.Simple{"k": a},
	}
	apache := thrift.NewTMemoryBuffer()
	require.NoError(t, want.Write(thrift.NewTBinaryProtocolTransport(apache)))
	size := apache.Len()
	require.Equal(t, size, frugal.EncodedSize(want))
	require.Equal(t, size, freflect.EncodedSize(want))
	require.Equal(t, size, want.BLength())
	plain, fast := make([]byte, size), make([]byte, size)
	n, err := frugal.EncodeObject(plain, nil, want)
	require.NoError(t, err)
	require.Equal(t, size, n)
	require.Equal(t, size, want.FastWriteNocopy(fast, nil))
	ref, err := freflect.Append(nil, want)
	require.NoError(t, err)
	for writer, buf := range map[string][]byte{"frugal": plain, "reflect": ref, "kitex": fast, "apache": apache.Bytes()} {
		t.Run(writer, func(t *testing.T) {
			require.Len(t, buf, size)
			var got [4]baseline.Nesting
			n, err := frugal.DecodeObject(buf, &got[0])
			require.NoError(t, err)
			require.Equal(t, size, n)
			n, err = freflect.Decode(buf, &got[1])
			require.NoError(t, err)
			require.Equal(t, size, n)
			n, err = got[2].FastRead(buf)
			require.NoError(t, err)
			require.Equal(t, size, n)
			input := thrift.NewTMemoryBuffer()
			_, err = input.Write(buf)
			require.NoError(t, err)
			require.NoError(t, got[3].Read(thrift.NewTBinaryProtocolTransport(input)))
			require.Zero(t, input.Len())
			for i, name := range []string{"frugal", "reflect", "kitex", "apache"} {
				require.Equal(t, want, &got[i], "reader %s", name)
			}
		})
	}
}
