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
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/cloudwego/frugal"
	freflect "github.com/cloudwego/frugal/internal/reflect"
	"github.com/stretchr/testify/require"
)

func TestEagerMapPairs(t *testing.T) {
	for _, width := range []int{0, 1, 2, 8, 64} {
		for _, shift := range []int{0, 1, 3, 7, 63, 64} {
			x := makeArchListOfPtrStructs(width)
			for i, r := range x.Items {
				r.Attrs = map[string]string{"": fmt.Sprint(i), "\x00key": strings.Repeat("z", i*2)}
				if i == shift {
					switch shift {
					case 0:
						r.Attrs = map[string]string{strings.Repeat("z", 400): "", "a": "0"}
					case 1:
						r.Attrs["third"] = "another"
					case 3:
						r.Attrs = map[string]string{"": "first", "k": "second"}
					case 7:
						r.Attrs = nil
					case 63:
						r.Attrs = map[string]string{"ab": "y", "cd": "q"}
					}
				}
			}
			_ = frugal.EncodedSize(x)
			if width > 1 && shift != 1 {
				x.Items[1].Attrs = map[string]string{"": "07", "\x00key": "22"}
			}
			ref, e := freflect.Append(nil, x)
			if e != nil || frugal.EncodedSize(x) != len(ref) {
				t.Fatal("size", width, shift, e)
			}
			dst := make([]byte, len(ref))
			if n, e := frugal.EncodeObject(dst, nil, x); e != nil || n != len(dst) {
				t.Fatal(n, e)
			}
			appended, e := frugal.AppendObject(nil, x)
			if e != nil {
				t.Fatal(e)
			}
			for _, w := range [][]byte{dst, appended} {
				var got ArchListOfPtrStructs
				if n, e := freflect.Decode(w, &got); e != nil || n != len(ref) || !reflect.DeepEqual(&got, x) {
					t.Fatalf("width=%d shift=%d error=%v", width, shift, e)
				}
			}
			if width == 8 {
				for i := 0; i < len(ref); i++ {
					buf := make([]byte, len(ref))
					buf[i] = 0xfe
					if _, e := frugal.EncodeObject(buf[:i:i], nil, x); e == nil || buf[i] != 0xfe {
						t.Fatal("short", i)
					}
				}
			}
		}
	}
}

// Exercise the two decoders with separate destinations. Overwrite the wire
// before the first read so an accidental input alias is observable.
func TestEagerStringLists(t *testing.T) {
	type record struct {
		Values []string          `frugal:"1,default,list<string>"`
		Attrs  map[string]string `frugal:"2,default,map<string:string>"`
		Tail   string            `frugal:"3,default,string"`
	}
	d := frugal.NewReusableDecoder()
	var reused record
	for _, n := range []int{0, 1, 15, 16, 32, 256, 512, 513} {
		for _, width := range []int{0, 1, 21, 124, 2049} {
			for _, change := range []int{-1, 0, n - 1} {
				v := record{Values: make([]string, n), Attrs: map[string]string{"a": "b", "c": "d"}, Tail: "end"}
				for i := range v.Values {
					size := width
					if i == change {
						size += 3
					}
					v.Values[i] = strings.Repeat(string(rune('a'+i%26)), size)
				}
				wire, err := freflect.Append(nil, &v)
				require.NoError(t, err)
				var plain record
				k, err := frugal.DecodeObject(wire, &plain)
				require.NoError(t, err)
				require.Equal(t, len(wire), k)
				k, err = d.DecodeObject(wire, &reused)
				require.NoError(t, err)
				require.Equal(t, len(wire), k)
				for i := range wire {
					wire[i] = 0xff
				}
				require.Equal(t, v, plain)
				require.Equal(t, v, reused)
				reused.Values = append(reused.Values, "new")
				reused.Attrs["a"] = "changed"
				for i := 0; i < 10; i++ {
					reused.Attrs[fmt.Sprint(i)] = "extra"
				}
				require.Equal(t, v, plain)
			}
		}
	}
}

func TestEagerDecodeRecovery(t *testing.T) {
	type record struct {
		Values []string          `frugal:"1,default,list<string>"`
		Attrs  map[string]string `frugal:"2,default,map<string:string>"`
	}
	v := record{make([]string, 32), map[string]string{"key": "value", "other": "\x00tail"}}
	for i := range v.Values {
		v.Values[i] = "abc"
	}
	frame, err := freflect.Append(nil, &v)
	require.NoError(t, err)
	d := frugal.NewReusableDecoder()
	var got record
	bad := func(buf []byte) {
		_, err := frugal.DecodeObject(buf, new(record))
		require.Error(t, err)
		_, err = d.DecodeObject(buf, &got)
		require.Error(t, err)
		n, err := d.DecodeObject(frame, &got)
		require.NoError(t, err)
		require.Equal(t, len(frame), n)
		require.Equal(t, v, got)
	}
	for end := range frame {
		bad(frame[:end:end])
	}
	// After the field and list headers, each element is 4+3 bytes.
	// The map starts with a 3-byte field header and a 6-byte map header.
	for _, off := range []int{8, 8 + 7, 8 + 31*7, 8 + 32*7 + 9} {
		for _, size := range []uint32{0x7fffffff, 0x80000000, 0xffffffff} {
			broken := append([]byte(nil), frame...)
			binary.BigEndian.PutUint32(broken[off:], size)
			bad(broken)
		}
	}
}

func TestEagerMapList(t *testing.T) {
	type record struct {
		Root map[string]string   `frugal:"1,default,map<string:string>"`
		List []map[string]string `frugal:"2,default,list<map<string:string>>"`
	}
	v := record{
		Root: map[string]string{"x": "x", "y": "y"},
		List: []map[string]string{
			{"a": "one", "b": "two"},
			{"a": "old", "b": "new"},
			{},
			{"a": "three", "b": "four"},
			{"a": "five", "c": "six"},
			{"b": "seven", "d": strings.Repeat("v", 3000)},
		},
	}
	wire := make([]byte, frugal.EncodedSize(&v))
	// Keep the same wire size while changing both keys and values between calls.
	v.List[0] = map[string]string{"k": "aaa", "z": "bbb"}
	v.List[1] = map[string]string{"k": "ccc", "z": "ddd"}
	n, err := frugal.EncodeObject(wire, nil, &v)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	var got record
	n, err = freflect.Decode(wire, &got)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, v, got)
}

// Duplicate keys on the wire keep the last value. Both entries must still
// be consumed, and the map must support ordinary updates and deletion.
func TestEagerDuplicateKeys(t *testing.T) {
	type record struct {
		Attrs map[string]string `frugal:"1,default,map<string:string>"`
	}
	wire := []byte{13, 0, 1, 11, 11, 0, 0, 0, 2,
		0, 0, 0, 1, 'k', 0, 0, 0, 1, '1',
		0, 0, 0, 1, 'k', 0, 0, 0, 1, '2', 0}
	var dst record
	n, err := frugal.DecodeObject(wire, &dst)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, map[string]string{"k": "2"}, dst.Attrs)
	dst.Attrs["x"] = "3"
	delete(dst.Attrs, "k")
	require.Equal(t, map[string]string{"x": "3"}, dst.Attrs)
}

func TestEagerPayloadSize(t *testing.T) {
	type payload struct {
		Before string   `frugal:"1,default,string"`
		Names  []string `frugal:"2,default,list<string>"`
		Blobs  [][]byte `frugal:"3,default,list<binary>"`
		IDs    []int32  `frugal:"4,default,list<i32>"`
		Keys   []string `frugal:"5,default,set<string>"`
		After  string   `frugal:"6,default,string"`
	}
	type child struct {
		ByID map[int64]*payload `frugal:"1,default,map<i64:payload>"`
	}
	type optional struct {
		Names []string `frugal:"1,optional,list<string>"`
		Items [][]byte `frugal:"2,optional,list<binary>"`
	}
	check := func(v interface{}) {
		t.Helper()
		wire, err := freflect.Append(nil, v)
		require.NoError(t, err)
		require.Equal(t, len(wire), frugal.EncodedSize(v))
		dst := make([]byte, len(wire))
		n, err := frugal.EncodeObject(dst, nil, v)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Equal(t, wire, dst)
		out, err := frugal.AppendObject(nil, v)
		require.NoError(t, err)
		require.Equal(t, wire, out)
	}
	v := payload{Before: "head", After: "tail"}
	check(&v)
	v.Names = []string{"", "x", "abc"}
	v.Blobs = [][]byte{nil, {}, {0, 0xff, 1}}
	v.IDs = []int32{0, 1, -1}
	v.Keys = []string{"k", "key"}
	check(&v)
	v.Names[1] = strings.Repeat("w", 4097)
	v.Blobs[0] = []byte("update")
	check(&v)
	check(&child{map[int64]*payload{5: &v}})
	check(&optional{})
	check(&optional{Names: []string{}, Items: [][]byte{}})
	check(&optional{Names: v.Names, Items: v.Blobs})
}
