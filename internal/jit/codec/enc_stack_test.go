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
	"runtime"
	"testing"
	"unsafe"
)

type stackGrowthWriter struct{ called bool }

//go:noinline
func growWriterStack(depth int) {
	var block [4096]byte
	if depth > 0 {
		growWriterStack(depth - 1)
	}
	runtime.KeepAlive(&block)
}

func (w *stackGrowthWriter) WriteDirect(_ []byte, _ int) error {
	w.called = true
	growWriterStack(64)
	return nil
}

func TestEncodeResumesIntoStackBuffer(t *testing.T) {
	type record struct {
		Body []byte `frugal:"1,default,binary"`
		Tail int32  `frugal:"2,required,i32"`
	}
	v := &record{Body: make([]byte, 4096), Tail: 0x12345678}
	want, err := AppendObject(nil, v)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the buffer local. The writer never sees it, only the payload.
	var buf [4200]byte
	w := new(stackGrowthWriter)
	n, err := EncodeObject(buf[:len(want)], w, v)
	if err != nil || !w.called || n != len(want) {
		t.Fatalf("called=%t n=%d err=%v", w.called, n, err)
	}
	for i, b := range want {
		if buf[i] != b {
			t.Fatalf("wire byte %d after writer callback = %x, want %x", i, buf[i], b)
		}
	}
}

// The encoder keeps a numeric address across calls into Go. A fresh
// goroutine exercises stack growth before checking the typed address.
// Never dereference an address stored as an integer.
func TestDirectWordSurvivesGrowth(t *testing.T) {
	result := make(chan bool, 1)
	go func() {
		p := new(int)
		*p = 91
		slot := newDirectWord(unsafe.Pointer(p))
		before := uintptr(unsafe.Pointer(slot))
		growWriterStack(128)
		runtime.GC()
		result <- before == uintptr(unsafe.Pointer(slot)) && *slot == unsafe.Pointer(p)
		runtime.KeepAlive(slot)
	}()
	if !<-result {
		t.Fatal("VM input slot changed during stack growth")
	}
}

func TestEncodeDirectValues(t *testing.T) {
	type wrapper struct {
		M map[string]string `frugal:"7,default,map<string:string>"`
	}
	m := map[string]string{"k": "v"}
	want := []byte{11, 11, 0, 0, 0, 1, 0, 0, 0, 1, 'k', 0, 0, 0, 1, 'v'}
	boxed := append(append([]byte{13, 0, 7}, want...), 0)
	for _, tc := range []struct {
		input any
		wire  []byte
	}{{m, want}, {wrapper{m}, boxed}, {&wrapper{m}, boxed}, {&m, want}} {
		n := EncodedSize(tc.input)
		if n != len(tc.wire) {
			t.Fatalf("%T measured %d", tc.input, n)
		}
		buf := make([]byte, n)
		used, err := EncodeObject(buf, nil, tc.input)
		if used != n || err != nil || string(buf) != string(tc.wire) {
			t.Fatalf("%T wrote %d bytes, %x, error %v", tc.input, used, buf, err)
		}
		raw, err := AppendObject([]byte{81}, tc.input)
		if err != nil || len(raw) != 1+n || raw[0] != 81 || string(raw[1:]) != string(tc.wire) {
			t.Fatalf("%T append %x, error %v", tc.input, raw, err)
		}
	}
}
