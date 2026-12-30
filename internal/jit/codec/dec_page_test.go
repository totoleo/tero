//go:build arm64 || amd64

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
	"encoding/binary"
	"runtime"
	"testing"
)

func TestDecodeWorkerReleasesLargePage(t *testing.T) {
	for _, n := range []int{defaultSlabSize, defaultSlabSize + 1, defaultSlabSize * 64} {
		var w decWorker
		w.slab.ensure(n, 8)
		prev := w.slab.buf[:n:n]
		prev[0], prev[n-1] = 9, 8
		w.slab.pos = n
		w.releaseLargePage()
		if n > defaultSlabSize {
			if w.slab.buf != nil || w.slab.pos != 0 {
				t.Fatal("kept a dedicated list allocation")
			}
		} else if len(w.slab.buf) != n || w.slab.pos != n {
			t.Fatal("rewound a normal page")
		}
		next := w.slab.allocBytes([]byte{1, 2})
		next[0]++
		if cap(next) != 2 || prev[0] != 9 || prev[n-1] != 8 {
			t.Fatal("aliased output after refill")
		}
	}
}
func TestDecodeWorkerLargeListRetry(t *testing.T) {
	type frame struct {
		Numbers []int64 `frugal:"1,default,list<i64>"`
		Text    string  `frugal:"2,default,string"`
	}
	const n = defaultSlabSize/8 + 1
	wire := make([]byte, 8+8*n)
	wire[0], wire[2], wire[3] = 15, 1, 10
	binary.BigEndian.PutUint32(wire[4:], n)
	for i := 0; i < n; i++ {
		binary.BigEndian.PutUint64(wire[8+i*8:], uint64(3*i+1))
	}
	var v frame
	if _, err := DecodeObject(wire, &v); err == nil || len(v.Numbers) != n || cap(v.Numbers) != n {
		t.Fatal("missing STOP should leave the decoded list")
	}
	held := v.Numbers
	wire = append(wire, 11, 0, 2, 0, 0, 0, 2, 65, 66, 0)
	if used, err := DecodeObject(wire, &v); err != nil || used != len(wire) || v.Text != "AB" || len(v.Numbers) != n || cap(v.Numbers) != n {
		t.Fatalf("retry consumed %d, error %v", used, err)
	}
	v.Numbers[0] = 0
	grown := append(v.Numbers, 4)
	grown[n] = 9
	for i := range wire {
		wire[i] = 0
	}
	runtime.GC()
	if v.Text != "AB" || held[0] != 1 || held[n-1] != 3*(n-1)+1 || v.Numbers[0] != 0 {
		t.Fatal("lost an owned result across retry or GC")
	}
}
