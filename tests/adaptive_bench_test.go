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
	"fmt"
	"runtime"
	"testing"

	"github.com/cloudwego/frugal"
	freflect "github.com/cloudwego/frugal/internal/reflect"
)

// This file can also be copied to the pre-specialization revision.
func BenchmarkAdaptiveContainers(b *testing.B) {
	type children struct {
		Rows map[int32][]*ArchMapVal `frugal:"1,default,map<i32:list<ArchMapVal>>"`
	}
	x := &children{Rows: make(map[int32][]*ArchMapVal)}
	for i := 0; i < 128; i++ {
		k := int32(i/2 - 60)
		x.Rows[k] = append(x.Rows[k], &ArchMapVal{ID: int64(i), Name: fmt.Sprintf("r%03d-0", i), Score: float64(i) / 3})
	}
	wire, err := freflect.Append(nil, x)
	if err != nil {
		b.Fatal(err)
	}
	encode := func(b *testing.B, v any) {
		n := frugal.EncodedSize(v)
		out := make([]byte, n)
		b.SetBytes(int64(n))
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			got, e := frugal.EncodeObject(out[:frugal.EncodedSize(v)], nil, v)
			if e != nil || got != n {
				b.Fatal(got, e)
			}
		}
	}
	b.Run("ShortLists/Encode", func(b *testing.B) { encode(b, x) })
	for _, op := range []string{"Decode", "ReadEditWrite"} {
		b.Run("ShortLists/"+op, func(b *testing.B) {
			var keep [8]*children
			out := make([]byte, 2*len(wire))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				dst := new(children)
				n, e := frugal.DecodeObject(wire, dst)
				if e != nil || n != len(wire) {
					b.Fatal(n, e)
				}
				if op == "ReadEditWrite" {
					var sum int64
					for k, row := range dst.Rows {
						for _, v := range row {
							sum += int64(k) + v.ID + int64(v.Score) + int64(v.Name[len(v.Name)-1])
						}
						if k%4 == 0 {
							row[0].ID++
							dst.Rows[k] = append(row, &ArchMapVal{ID: sum})
						}
					}
					size := frugal.EncodedSize(dst)
					if wrote, e := frugal.EncodeObject(out[:size], nil, dst); e != nil || wrote != size {
						b.Fatal(wrote, e)
					}
				}
				keep[i%8] = dst
			}
			runtime.KeepAlive(keep)
		})
	}
	type groups struct {
		Rows map[int32][]map[string]string `frugal:"1,default,map<i32:list<map<string:string>>>"`
	}
	for _, mode := range []string{"Stable", "TwoSets", "Changing"} {
		b.Run("SiblingLists/"+mode, func(b *testing.B) {
			v := &groups{Rows: make(map[int32][]map[string]string)}
			for i := 0; i < 64; i++ {
				key := 0
				if mode == "Changing" {
					key = i
				} else if mode == "TwoSets" {
					key = i % 2
				}
				v.Rows[int32(i)] = []map[string]string{{"cat": "x", fmt.Sprintf("k%02d", key): fmt.Sprint(i)}}
			}
			encode(b, v)
		})
	}
}
