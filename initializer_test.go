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

package frugal

import (
	"fmt"
	"testing"
	"time"
)

// Initializers may call the codec for a different, independent type.
// The inner calls must not require Pretouch or any previous traffic.
type duringRead struct {
	X int32 `frugal:"1,default,i32"`
}
type duringSize struct {
	X int32 `frugal:"2,default,i32"`
}

func (a *duringRead) InitDefault() {
	type other struct {
		V int32 `frugal:"3,required,i32"`
	}
	var out other
	b := []byte{8, 0, 3, 0, 0, 0, 9, 0}
	if n, err := DecodeObject(b, &out); err != nil || n != len(b) || out.V != 9 {
		panic("nested decode failed")
	}
	a.X = out.V
}

func (a *duringSize) InitDefault() {
	type other struct {
		V string `frugal:"4,default,string"`
	}
	v := &other{"ok"}
	if EncodedSize(v) != 10 {
		panic("nested size failed")
	}
	var b [10]byte
	if n, err := EncodeObject(b[:], nil, v); err != nil || n != len(b) {
		panic("nested encode failed")
	}
	a.X = 3
}

func TestIndependentInitializer(t *testing.T) {
	done := make(chan error, 1)
	go func() {
		var out duringRead
		b := []byte{8, 0, 1, 0, 0, 0, 7, 0}
		if n, err := DecodeObject(b, &out); err != nil || n != len(b) || out.X != 7 {
			done <- fmt.Errorf("read consumed %d, value %d, err %v", n, out.X, err)
			return
		}
		if n := EncodedSize(&duringSize{X: 4}); n != 8 {
			done <- fmt.Errorf("size %d, want 8", n)
			return
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("independent InitDefault call blocked")
	}
}
