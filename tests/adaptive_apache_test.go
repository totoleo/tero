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
	"testing"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/cloudwego/frugal"
	"github.com/cloudwego/frugal/tests/kitex_gen/baseline"
	"github.com/stretchr/testify/require"
)

// Exercise both i32 list paths against an independent binary protocol.
func TestAdaptiveApacheLists(t *testing.T) {
	type message struct {
		Rows  map[int32][]*baseline.Simple  `frugal:"1,default,map<i32:list<Simple>>"`
		Attrs map[int32][]map[string]string `frugal:"2,default,map<i32:list<map<string:string>>>"`
	}
	want := message{
		Rows: map[int32][]*baseline.Simple{-16: {
			{ByteField: -7, I64Field: 22, DoubleField: -1.5, StringField: "one", BinaryField: []byte{0xff, 0}, EnumField: baseline.Enums_ValueC},
			{I32Field: -5, StringField: "two", BinaryField: bytes.Repeat([]byte{7}, 1025)},
		}},
		Attrs: map[int32][]map[string]string{9: {{"": "a", "k": "b"}, {"": "x", "k": "y"}, {"z": "one", "q": "two"}}},
	}
	check := require.New(t)
	b := thrift.NewTMemoryBuffer()
	p := thrift.NewTBinaryProtocolTransport(b)
	check.NoError(p.WriteStructBegin("message"))
	// Reverse field order and insert an unknown field between the two.
	check.NoError(p.WriteFieldBegin("Attrs", thrift.MAP, 2))
	check.NoError(p.WriteMapBegin(thrift.I32, thrift.LIST, 1))
	check.NoError(p.WriteI32(9))
	check.NoError(p.WriteListBegin(thrift.MAP, len(want.Attrs[9])))
	for _, entries := range want.Attrs[9] {
		check.NoError(p.WriteMapBegin(thrift.STRING, thrift.STRING, len(entries)))
		for key, value := range entries {
			check.NoError(p.WriteString(key))
			check.NoError(p.WriteString(value))
		}
		check.NoError(p.WriteMapEnd())
	}
	check.NoError(p.WriteListEnd())
	check.NoError(p.WriteMapEnd())
	check.NoError(p.WriteFieldEnd())
	check.NoError(p.WriteFieldBegin("Extra", thrift.I16, 75))
	check.NoError(p.WriteI16(-19))
	check.NoError(p.WriteFieldEnd())
	check.NoError(p.WriteFieldBegin("Rows", thrift.MAP, 1))
	check.NoError(p.WriteMapBegin(thrift.I32, thrift.LIST, 1))
	check.NoError(p.WriteI32(-16))
	check.NoError(p.WriteListBegin(thrift.STRUCT, len(want.Rows[-16])))
	for _, row := range want.Rows[-16] {
		check.NoError(row.Write(p))
	}
	check.NoError(p.WriteListEnd())
	check.NoError(p.WriteMapEnd())
	check.NoError(p.WriteFieldEnd())
	check.NoError(p.WriteFieldStop())
	check.NoError(p.WriteStructEnd())
	var normal, reused message
	wire := b.Bytes()
	n, err := frugal.DecodeObject(wire, &normal)
	check.NoError(err)
	check.Equal(len(wire), n)
	decoder := frugal.NewReusableDecoder()
	n, err = decoder.DecodeObject(wire, &reused)
	check.NoError(err)
	check.Equal(len(wire), n)
	for i := range wire {
		wire[i] = 0xef
	}
	check.Equal(want, normal)
	check.Equal(want, reused)

	out, err := frugal.AppendObject(nil, &normal)
	check.NoError(err)
	check.Equal(frugal.EncodedSize(&normal), len(out))
	b.Reset()
	_, err = b.Write(out)
	check.NoError(err)
	_, err = p.ReadStructBegin()
	check.NoError(err)
	var got message
	for i := 0; i < 2; i++ {
		_, ft, id, err := p.ReadFieldBegin()
		check.NoError(err)
		check.Equal(thrift.TType(thrift.MAP), ft)
		kt, vt, size, err := p.ReadMapBegin()
		check.NoError(err)
		check.Equal(thrift.TType(thrift.I32), kt)
		check.Equal(thrift.TType(thrift.LIST), vt)
		check.Equal(1, size)
		key, err := p.ReadI32()
		check.NoError(err)
		et, count, err := p.ReadListBegin()
		check.NoError(err)
		switch id {
		case 1:
			check.Equal(thrift.TType(thrift.STRUCT), et)
			check.Equal(len(want.Rows[key]), count)
			got.Rows = map[int32][]*baseline.Simple{}
			for j := 0; j < count; j++ {
				row := new(baseline.Simple)
				check.NoError(row.Read(p))
				got.Rows[key] = append(got.Rows[key], row)
			}
		case 2:
			check.Equal(thrift.TType(thrift.MAP), et)
			check.Equal(len(want.Attrs[key]), count)
			got.Attrs = map[int32][]map[string]string{}
			for j := 0; j < count; j++ {
				k, v, c, err := p.ReadMapBegin()
				check.NoError(err)
				check.Equal(thrift.TType(thrift.STRING), k)
				check.Equal(thrift.TType(thrift.STRING), v)
				check.Equal(2, c)
				m := make(map[string]string)
				for z := 0; z < c; z++ {
					name, err := p.ReadString()
					check.NoError(err)
					value, err := p.ReadString()
					check.NoError(err)
					m[name] = value
				}
				check.NoError(p.ReadMapEnd())
				got.Attrs[key] = append(got.Attrs[key], m)
			}
		default:
			t.Fatalf("unexpected field %d", id)
		}
		check.NoError(p.ReadListEnd())
		check.NoError(p.ReadMapEnd())
		check.NoError(p.ReadFieldEnd())
	}
	_, ft, _, err := p.ReadFieldBegin()
	check.NoError(err)
	check.Equal(thrift.TType(thrift.STOP), ft)
	check.NoError(p.ReadStructEnd())
	check.Zero(b.Len())
	check.Equal(want, got)
}
