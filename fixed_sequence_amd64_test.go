//go:build amd64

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

import "testing"

// Twelve i64 fields plus their headers and STOP occupy 133 wire bytes.
// A map makes the parent take the general measurement program.
func TestFixedSequenceWideMultiplier(t *testing.T) {
	type row struct {
		V1  int64 `frugal:"1,required,i64"`
		V2  int64 `frugal:"2,required,i64"`
		V3  int64 `frugal:"3,required,i64"`
		V4  int64 `frugal:"4,required,i64"`
		V5  int64 `frugal:"5,required,i64"`
		V6  int64 `frugal:"6,required,i64"`
		V7  int64 `frugal:"7,required,i64"`
		V8  int64 `frugal:"8,required,i64"`
		V9  int64 `frugal:"9,required,i64"`
		V10 int64 `frugal:"10,required,i64"`
		V11 int64 `frugal:"11,required,i64"`
		V12 int64 `frugal:"12,required,i64"`
	}
	type message struct {
		Rows   []row           `frugal:"1,required,list<row>"`
		Values map[int64]int64 `frugal:"2,required,map<i64:i64>"`
	}
	for _, count := range []int{0, 1, 3} {
		m := &message{Rows: make([]row, count), Values: map[int64]int64{1: 2}}
		if count > 0 {
			m.Rows[count-1].V12 = 42
		}
		const elem = 12*(3+8) + 1
		want := 3 + 5 + count*elem + 3 + 6 + 16 + 1
		if n := EncodedSize(m); n != want {
			t.Errorf("%d rows measured %d bytes, want %d", count, n, want)
		}
		dst := make([]byte, want)
		if n, err := EncodeObject(dst, nil, m); err != nil || n != want {
			t.Errorf("%d rows wrote %d bytes, want %d: %v", count, n, want, err)
		}
	}
}
