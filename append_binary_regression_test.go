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

type appendBinaryBytes []byte

type appendBinaryNode struct {
	Next *appendBinaryNode `frugal:"1,optional,appendBinaryNode"`
	Data appendBinaryBytes `thrift:"Data,2,optional"`
}

type appendBinaryPointer struct {
	Data *appendBinaryBytes `frugal:"1,optional,binary"`
}

type appendBinaryMap struct {
	Entries map[*appendBinaryNode]*appendBinaryNode `frugal:"1,default,map<appendBinaryNode:appendBinaryNode>"`
}

// Append may write a field header before it reads an overlapping binary field.
// A retry after growing the output can no longer recover those source bytes.
func TestAppendObjectBinaryOverlap(t *testing.T) {
	prefix, payload := []byte("hdr"), []byte("payload")
	for _, tc := range []struct {
		name  string
		value func(appendBinaryBytes) any
	}{
		{"named", func(b appendBinaryBytes) any { return appendBinaryNode{Data: b} }},
		{"pointer", func(b appendBinaryBytes) any { return appendBinaryPointer{Data: &b} }},
		{"map-key", func(b appendBinaryBytes) any {
			return appendBinaryMap{map[*appendBinaryNode]*appendBinaryNode{{Data: b}: {}}}
		}},
		{"map-value", func(b appendBinaryBytes) any {
			return appendBinaryMap{map[*appendBinaryNode]*appendBinaryNode{{}: {Data: b}}}
		}},
		{"recursive", func(b appendBinaryBytes) any {
			return &appendBinaryNode{Next: &appendBinaryNode{Next: &appendBinaryNode{Data: b}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Single-entry maps have deterministic wire order.
			v := tc.value(bytes.Clone(payload))
			wire := make([]byte, frugal.EncodedSize(v))
			n, err := frugal.EncodeObject(wire, nil, v)
			if err != nil || n != len(wire) || !bytes.Contains(wire, payload) {
				t.Fatalf("invalid disjoint reference: n=%d wire=%x err=%v", n, wire, err)
			}
			want := append(bytes.Clone(prefix), wire...)
			for _, layout := range []struct {
				name   string
				room   int
				shared bool
			}{
				{"overlap", 256, true},
				{"short", 3, true},
				{"disjoint", 256, false},
			} {
				t.Run(layout.name, func(t *testing.T) {
					base := len(prefix)
					store := make([]byte, base+256)
					copy(store, prefix)
					src := bytes.Clone(payload)
					if layout.shared {
						src = store[base : base+len(payload)]
						copy(src, payload)
					}
					dst := store[: base : base+layout.room]
					got, err := frugal.AppendObject(dst, tc.value(src))
					if err != nil || !bytes.Equal(got, want) || !bytes.Equal(dst, prefix) || !bytes.Equal(src, payload) {
						t.Fatalf("got=%x want=%x prefix=%x source=%x err=%v", got, want, dst, src, err)
					}
					if !layout.shared && &got[0] != &dst[0] {
						t.Fatal("did not reuse disjoint destination with ample capacity")
					}
				})
			}
		})
	}
}
