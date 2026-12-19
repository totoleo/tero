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
	"github.com/cloudwego/frugal"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

type demoText struct {
	Key   *string `frugal:"1,optional,string"`
	Value *string `frugal:"2,optional,string"`
}

func pointerWire(k string, n int) []byte {
	payload := strings.Repeat("x", n)
	var v demoText
	if k != "" {
		v.Key = &k
	}
	if n != 0 {
		v.Value = &payload
	}
	b, err := frugal.AppendObject(nil, &v)
	if err != nil {
		panic(err)
	}
	return b
}

func demoRead(b []byte) demoText {
	var r demoText
	if n, err := frugal.DecodeObject(b, &r); err != nil || n != len(b) {
		panic("decode failed")
	}
	return r
}

func bytesNow() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestPointerLive(t *testing.T) {
	// A separate process with a single P, repeated explicit GCs outside the batch.
	old := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(old)
	for _, n := range []int{2048, 2049, 65536} {
		a, b, c := pointerWire("abc", n), pointerWire("abc", 0), pointerWire("", n)
		if x := demoRead(a); x.Value == nil || len(*x.Value) != n {
			t.Fatal(n)
		}
		for _, mode := range []string{"drop", "whole", "keep", "next"} {
			const rows = 256
			chosen := make([]demoText, rows)
			start := bytesNow()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for i := range chosen {
				switch mode {
				case "drop":
					_ = demoRead(a)
				case "whole":
					chosen[i] = demoRead(a)
				case "keep":
					chosen[i].Key = demoRead(a).Key
				case "next":
					chosen[i].Key = demoRead(b).Key
					_ = demoRead(c)
				}
			}
			runtime.ReadMemStats(&after)
			end := bytesNow()
			if mode != "drop" && *chosen[rows-1].Key != "abc" {
				t.Fatal(mode)
			}
			runtime.KeepAlive(chosen)
			runtime.KeepAlive(a)
			runtime.KeepAlive(b)
			runtime.KeepAlive(c)
			fmt.Printf("HEADER,%d,%s,%d,%.4f,%.4f,%.4f\n", n, mode, rows, float64(int64(end)-int64(start))/rows, float64(after.TotalAlloc-before.TotalAlloc)/rows, float64(after.Mallocs-before.Mallocs)/rows)
		}
	}
}

func BenchmarkPointerText(b *testing.B) {
	for _, n := range []int{2048, 2049, 65536} {
		data := pointerWire("abc", n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = demoRead(data)
			}
		})
	}
}
