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

package frugal_test

import (
	"bytes"
	"testing"

	"github.com/cloudwego/frugal"
)

// A field header can overwrite data before that field or a later field
// consumes it. Sharing the backing array is valid for ordinary []byte.
func TestEncodeObjectBinaryOverlap(t *testing.T) {
	type single struct {
		Data []byte `frugal:"1,default,binary"`
	}
	type list struct {
		Values [][]byte `frugal:"1,default,list<binary>"`
	}
	type dict struct {
		Values map[string][]byte `frugal:"1,default,map<string:binary>"`
	}
	for _, tc := range []struct {
		name  string
		value func([]byte) any
	}{
		{"single", func(b []byte) any { return &single{b} }},
		{"by-value", func(b []byte) any { return single{b} }},
		{"list", func(b []byte) any { return &list{[][]byte{[]byte("earlier"), b, b}} }},
		{"map", func(b []byte) any { return &dict{map[string][]byte{"one": b}} }},
		{"pointer", func(b []byte) any { p := appendBinaryBytes(b); return appendBinaryPointer{Data: &p} }},
		{"recursive", func(b []byte) any { return &appendBinaryNode{Next: &appendBinaryNode{Data: b}, Data: b} }},
		{"key", func(b []byte) any { return &appendBinaryMap{map[*appendBinaryNode]*appendBinaryNode{{Data: b}: {}}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, length := range []int{1, 8, 33, 65, 4097} {
				data := make([]byte, length)
				for i := range data {
					data[i] = byte(13 + i*31)
				}
				f := tc.value(data)
				ref := make([]byte, frugal.EncodedSize(f))
				if n, err := frugal.EncodeObject(ref, nil, f); err != nil || n != len(ref) || !bytes.Contains(ref, data) {
					t.Fatalf("bad disjoint reference %d %v", n, err)
				}
				for _, rel := range []int{-1, 0, 1, 6, len(ref) - 1, len(ref), len(ref) + 1} {
					for _, room := range []int{0, 29} {
						slab := bytes.Repeat([]byte{0xc5}, 64+len(ref)+room+len(data))
						src := slab[16+rel : 16+rel+len(data)]
						copy(src, data)
						input := tc.value(src)
						if n := frugal.EncodedSize(input); n != len(ref) {
							t.Fatalf("size %d != %d", n, len(ref))
						}
						want := bytes.Clone(slab)
						copy(want[16:], ref)
						n, e := frugal.EncodeObject(slab[16:16+len(ref)+room], nil, input)
						if e != nil || n != len(ref) || !bytes.Equal(want, slab) {
							t.Fatalf("length=%d relative=%d room=%d n=%d err=%v", length, rel, room, n, e)
						}
					}
				}
			}
		})
	}
}

func TestEncodeObjectShortBufferKeepsSpareCapacity(t *testing.T) {
	type message struct {
		Data []byte `frugal:"1,default,binary"`
	}
	// The caller may use the space after the destination for another
	// message. Here it is also the source of the binary field.
	data := []byte("other message")
	size := frugal.EncodedSize(&message{Data: data})
	for limit := 0; limit < size; limit++ {
		slab := bytes.Repeat([]byte{0x5a}, size+len(data))
		copy(slab[limit:], data)
		want := bytes.Clone(slab[limit:])
		input := &message{Data: slab[limit : limit+len(data)]}
		if n, err := frugal.EncodeObject(slab[:limit], nil, input); err == nil {
			t.Fatalf("len=%d: short write succeeded, n=%d", limit, n)
		}
		if !bytes.Equal(want, slab[limit:]) {
			t.Fatalf("len=%d: spare capacity changed from %x to %x", limit, want, slab[limit:])
		}
	}
}
