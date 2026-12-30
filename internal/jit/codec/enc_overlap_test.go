//go:build (amd64 || arm64) && !race && !appengine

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
	"errors"
	"runtime"
	"testing"
)

type notYetReached struct {
	B []byte `frugal:"1,default,binary"`
}

func (*notYetReached) InitDefault() { panic("first error must stop before this type") }

func TestOverlapDoesNotMeasureLateFields(t *testing.T) {
	type parent struct {
		Set  []int32                  `frugal:"1,default,set<i32>"`
		B    []byte                   `frugal:"2,default,binary"`
		Rows map[int32]*notYetReached `frugal:"3,optional,map<i32:notYetReached>"`
	}
	for _, tc := range []struct {
		capacity, n int
		want        error
	}{{100, 3, errDuplicated}, {1, 0, errNoMem}} {
		out := bytes.Repeat([]byte{97}, tc.capacity)
		v := &parent{[]int32{1, 1}, out[:1], map[int32]*notYetReached{1: {[]byte("late")}}}
		n, err := EncodeObject(out, nil, v)
		if n != tc.n || !errors.Is(err, tc.want) {
			t.Fatalf("n=%d, err=%v", n, err)
		}
	}
}

func TestOverlappingBinarySetUsesOriginalValues(t *testing.T) {
	type record struct {
		Set [][]byte `frugal:"1,default,set<binary>"`
	}
	for _, b := range []byte{97, 14} {
		first := bytes.Repeat([]byte{97}, 19)
		want := bytes.Clone(first)
		n, e := EncodeObject(want, nil, &record{[][]byte{{97}, {b}}})
		got, err := EncodeObject(first, nil, &record{[][]byte{first[:1], {b}}})
		if n != got || !errors.Is(err, e) || !bytes.Equal(first, want) {
			t.Fatalf("second byte %d, separate %d/%v shared %d/%v", b, n, e, got, err)
		}
	}
}

type overlapWriter struct {
	dst, kept []byte
	left      int
	failure   error
}

func (w *overlapWriter) WriteDirect(p []byte, n int) error {
	w.kept, w.left = p, n
	growWriterStack(32)
	runtime.GC()
	if !bytes.Equal(w.dst[:7], []byte{11, 0, 1, 0, 0, 16, 0}) {
		panic("missing prefix")
	}
	return w.failure
}

func TestWriterRetainsOriginalBinary(t *testing.T) {
	type packet struct {
		Data    []byte `frugal:"1,default,binary"`
		Trailer []byte `frugal:"2,default,binary"`
	}
	for _, off := range []int{0, 6, 7, 8, 4112} {
		for _, fail := range []error{nil, errors.New("rejected")} {
			mem := bytes.Repeat([]byte{97}, 4112+4096)
			src := mem[off : off+4096]
			out := mem[:4112:4112]
			w := &overlapWriter{dst: out, failure: fail}
			n, e := EncodeObject(out, w, &packet{src, out[:1]})
			if e != fail || w.left != 9 || len(w.kept) != 4096 || cap(w.kept) != 4096 || (&w.kept[0] == &src[0]) != (off >= len(out)) {
				t.Fatalf("offset=%d, event %v/%d remaining=%d", off, e, n, w.left)
			}
			if fail != nil && n != 7 || fail == nil && (n != len(out) || !bytes.Equal(out[4103:], []byte{11, 0, 2, 0, 0, 0, 1, 97, 0})) {
				t.Fatalf("offset=%d, n=%d, trailer=%x", off, n, out[4103:])
			}
			runtime.GC()
			if !bytes.Equal(w.kept, bytes.Repeat([]byte{97}, 4096)) {
				t.Fatal("payload changed")
			}
		}
	}
}
