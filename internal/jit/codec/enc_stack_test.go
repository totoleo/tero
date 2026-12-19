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
