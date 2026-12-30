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
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/cloudwego/frugal"
	"github.com/stretchr/testify/require"
)

type containerInterop struct {
	ID      int32                         `frugal:"1,required,i32"`
	Strings []string                      `frugal:"2,default,list<string>"`
	Attrs   map[string]string             `frugal:"3,default,map<string:string>"`
	Groups  map[int32][]map[string]string `frugal:"4,default,map<i32:list<map<string:string>>>"`
	Title   *string                       `frugal:"5,optional,string"`
	Blob    []byte                        `frugal:"6,default,binary"`
}

// The reference writer deliberately changes field order and inserts an
// unknown nested container. No Tero code is used to construct the input.
func writeContainerApache(t *testing.T, v *containerInterop, duplicate bool) []byte {
	t.Helper()
	mem := thrift.NewTMemoryBuffer()
	p := thrift.NewTBinaryProtocolTransport(mem)
	check := func(err error) { t.Helper(); require.NoError(t, err) }
	writeMap := func(m map[string]string) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		check(p.WriteMapBegin(thrift.STRING, thrift.STRING, len(m)))
		for _, k := range keys {
			check(p.WriteString(k))
			check(p.WriteString(m[k]))
		}
		check(p.WriteMapEnd())
	}
	check(p.WriteStructBegin("containerInterop"))
	check(p.WriteFieldBegin("Groups", thrift.MAP, 4))
	check(p.WriteMapBegin(thrift.I32, thrift.LIST, len(v.Groups)))
	for _, key := range []int32{-1234567, 17, 32769} {
		row, ok := v.Groups[key]
		if !ok {
			continue
		}
		check(p.WriteI32(key))
		check(p.WriteListBegin(thrift.MAP, len(row)))
		for _, attrs := range row {
			writeMap(attrs)
		}
		check(p.WriteListEnd())
	}
	check(p.WriteMapEnd())
	check(p.WriteFieldEnd())
	check(p.WriteFieldBegin("Ignored", thrift.LIST, 193))
	check(p.WriteListBegin(thrift.SET, 1))
	check(p.WriteSetBegin(thrift.STRING, 2))
	check(p.WriteString("ignore"))
	check(p.WriteString("me"))
	check(p.WriteSetEnd())
	check(p.WriteListEnd())
	check(p.WriteFieldEnd())
	check(p.WriteFieldBegin("Strings", thrift.LIST, 2))
	check(p.WriteListBegin(thrift.STRING, len(v.Strings)))
	for _, s := range v.Strings {
		check(p.WriteString(s))
	}
	check(p.WriteListEnd())
	check(p.WriteFieldEnd())
	if v.Title != nil {
		check(p.WriteFieldBegin("Title", thrift.STRING, 5))
		check(p.WriteString(*v.Title))
		check(p.WriteFieldEnd())
	}
	check(p.WriteFieldBegin("Attrs", thrift.MAP, 3))
	if duplicate {
		check(p.WriteMapBegin(thrift.STRING, thrift.STRING, 2))
		for _, item := range []string{"dup", "old", "dup", "last"} {
			check(p.WriteString(item))
		}
		check(p.WriteMapEnd())
	} else {
		writeMap(v.Attrs)
	}
	check(p.WriteFieldEnd())
	check(p.WriteFieldBegin("Blob", thrift.STRING, 6))
	check(p.WriteBinary(v.Blob))
	check(p.WriteFieldEnd())
	check(p.WriteFieldBegin("ID", thrift.I32, 1))
	check(p.WriteI32(v.ID))
	check(p.WriteFieldEnd())
	check(p.WriteFieldStop())
	check(p.WriteStructEnd())
	return mem.Bytes()
}

// Read by field id and reject unexpected types or repeated keys emitted
// by the encoder. Map iteration order has no significance.
func readContainerApache(t *testing.T, wire []byte) containerInterop {
	t.Helper()
	mem := thrift.NewTMemoryBuffer()
	_, err := mem.Write(wire)
	require.NoError(t, err)
	p := thrift.NewTBinaryProtocolTransport(mem)
	check := func(err error) { t.Helper(); require.NoError(t, err) }
	text := func() string { s, e := p.ReadString(); check(e); return s }
	readMap := func() map[string]string {
		kt, vt, n, e := p.ReadMapBegin()
		check(e)
		require.Equal(t, thrift.TType(thrift.STRING), kt)
		require.Equal(t, thrift.TType(thrift.STRING), vt)
		require.True(t, n >= 0 && n <= 1000)
		m := make(map[string]string, n)
		for i := 0; i < n; i++ {
			k := text()
			_, ok := m[k]
			require.False(t, ok)
			m[k] = text()
		}
		check(p.ReadMapEnd())
		return m
	}
	_, err = p.ReadStructBegin()
	check(err)
	var out containerInterop
	tags := map[int16]thrift.TType{1: thrift.I32, 2: thrift.LIST, 3: thrift.MAP, 4: thrift.MAP, 5: thrift.STRING, 6: thrift.STRING}
	for {
		_, tt, id, e := p.ReadFieldBegin()
		check(e)
		if tt == thrift.STOP {
			break
		}
		require.Equal(t, tags[id], tt)
		delete(tags, id)
		switch id {
		case 1:
			out.ID, e = p.ReadI32()
			check(e)
		case 2:
			tag, n, err := p.ReadListBegin()
			check(err)
			require.Equal(t, thrift.TType(thrift.STRING), tag)
			require.True(t, n >= 0 && n <= 2048)
			out.Strings = make([]string, n)
			for i := range out.Strings {
				out.Strings[i] = text()
			}
			check(p.ReadListEnd())
		case 3:
			out.Attrs = readMap()
		case 4:
			k, v, n, err := p.ReadMapBegin()
			check(err)
			require.Equal(t, thrift.TType(thrift.I32), k)
			require.Equal(t, thrift.TType(thrift.LIST), v)
			require.True(t, n >= 0 && n <= 1000)
			out.Groups = make(map[int32][]map[string]string, n)
			for i := 0; i < n; i++ {
				key, err := p.ReadI32()
				check(err)
				_, ok := out.Groups[key]
				require.False(t, ok)
				tag, count, err := p.ReadListBegin()
				check(err)
				require.Equal(t, thrift.TType(thrift.MAP), tag)
				require.True(t, count >= 0 && count <= 1024)
				row := make([]map[string]string, count)
				for j := range row {
					row[j] = readMap()
				}
				check(p.ReadListEnd())
				out.Groups[key] = row
			}
			check(p.ReadMapEnd())
		case 5:
			s := text()
			out.Title = &s
		case 6:
			out.Blob, e = p.ReadBinary()
			check(e)
		default:
			t.Fatalf("unexpected field %d", id)
		}
		check(p.ReadFieldEnd())
	}
	delete(tags, 5)
	require.Empty(t, tags)
	check(p.ReadStructEnd())
	require.Zero(t, mem.Len())
	return out
}

func TestApacheContainerInterop(t *testing.T) {
	d := frugal.NewReusableDecoder()
	var reused containerInterop
	for i, count := range []int{3, 0, 1, 2, 3, 8, 9, 15, 16, 17, 18, 32, 64, 127, 256, 1025, 3} {
		t.Run(fmt.Sprintf("n%d-case%d", count, i), func(t *testing.T) {
			v := containerInterop{ID: int32(-i - 1), Strings: make([]string, count),
				Attrs:  map[string]string{"x": "y", "\x00s": "\xff\x80"},
				Groups: map[int32][]map[string]string{-1234567: {}, 17: {{}, {"a": "b", "c": "d"}}, 32769: {{"世界": "\x00", "z": "42"}}},
				Blob:   []byte{0xff, 0, 0x12, 0x80}}
			for j := range v.Strings {
				n := []int{1, 2, 3, 0, 31, 32, 33, 63, 64, 65, 2047, 2048, 2049}[(j+i)%13]
				if count == 3 {
					n = j + 1
				}
				v.Strings[j] = strings.Repeat(string([]byte{byte(j + 1)}), n)
			}
			if i%3 != 1 {
				s := strings.Repeat("p", []int{65536, 3, 2048, 2049}[i%4])
				v.Title = &s
			}
			duplicate := i%4 == 2
			if duplicate {
				v.Attrs = map[string]string{"dup": "last"}
			}
			wire := writeContainerApache(t, &v, duplicate)
			stream := append(bytes.Clone(wire), wire...)
			var owned containerInterop
			n, err := frugal.DecodeObject(stream, &owned)
			require.NoError(t, err)
			require.Equal(t, len(wire), n)
			_, err = d.DecodeObject(stream[:len(wire)-1], &reused)
			require.Error(t, err)
			used, err := d.DecodeObject(stream[n:], &reused)
			require.NoError(t, err)
			require.Equal(t, len(wire), used)
			for k := range stream {
				stream[k] = 0x9d
			}
			if i%5 == 0 {
				runtime.GC()
			}
			require.Equal(t, v, owned)
			require.Equal(t, v, reused)
			for _, got := range []*containerInterop{&owned, &reused} {
				for round := 0; round < 2; round++ {
					size := frugal.EncodedSize(got)
					require.True(t, size > 0 && size < 5<<20)
					buf := bytes.Repeat([]byte{0x71}, size+8)
					n, err := frugal.EncodeObject(buf[:size], nil, got)
					require.NoError(t, err)
					require.Equal(t, size, n)
					require.Equal(t, bytes.Repeat([]byte{0x71}, 8), buf[size:])
					require.Equal(t, *got, readContainerApache(t, buf[:size]))
					out, err := frugal.AppendObject([]byte("pre"), got)
					require.NoError(t, err)
					require.Equal(t, size+3, len(out))
					require.Equal(t, "pre", string(out[:3]))
					require.Equal(t, *got, readContainerApache(t, out[3:]))
					if round == 0 {
						got.Groups[17][1]["fresh"] = "changed"
						got.Attrs["long"] = strings.Repeat("x", 2201)
						delete(got.Attrs, "x")
						got.Strings = append(got.Strings, "more")
						got.Blob[0] ^= 0x1a
					}
				}
			}
		})
	}
}
