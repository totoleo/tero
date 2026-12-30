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
	"math/rand"
	"testing"

	"github.com/cloudwego/frugal"
)

// One operation processes every archetype once. The mix is deliberately
// unweighted, so it does not imply a production traffic distribution.
func BenchmarkEagerMix(b *testing.B) {
	cases := allArchetypeCases()
	wires := make([][]byte, len(cases))
	outs := make([][]byte, len(cases))
	var size int64
	for i, c := range cases {
		wire, err := frugal.AppendObject(nil, c.val)
		if err != nil {
			b.Fatal(err)
		}
		wires[i] = wire
		outs[i] = make([]byte, len(wire))
		size += int64(len(wire))
	}
	b.Run("Encode", func(b *testing.B) {
		b.SetBytes(size)
		for j := 0; j < b.N; j++ {
			for i, c := range cases {
				n, err := frugal.EncodeObject(outs[i][:frugal.EncodedSize(c.val)], nil, c.val)
				if err != nil || n != len(wires[i]) {
					b.Fatal(n, err)
				}
			}
		}
	})
	b.Run("Decode", func(b *testing.B) {
		b.SetBytes(size)
		for j := 0; j < b.N; j++ {
			for i, c := range cases {
				n, err := frugal.DecodeObject(wires[i], c.newV())
				if err != nil || n != len(wires[i]) {
					b.Fatal(n, err)
				}
			}
		}
	})
}

// Use different two-key sets on every item to measure a failed prediction.
func BenchmarkEagerChangingKeys(b *testing.B) {
	v := makeArchListOfPtrStructs(64)
	for i, item := range v.Items {
		item.Attrs = map[string]string{"cat": "c0", fmt.Sprintf("k%02d", i): "feed"}
	}
	dst := make([]byte, frugal.EncodedSize(v))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, err := frugal.EncodeObject(dst[:frugal.EncodedSize(v)], nil, v)
		if err != nil || n != len(dst) {
			b.Fatal(n, err)
		}
	}
}

var eagerSum int

// Charge decoding, reading every string, mutation and growing the result
// to the same operation. Rotate inputs so consecutive frames differ.
func BenchmarkEagerConsume(b *testing.B) {
	for _, kind := range []string{"Uniform", "Variable"} {
		var wires [32][]byte
		rng := rand.New(rand.NewSource(132))
		for j := range wires {
			v := makeArchPrimAndStringSlices(256)
			for i := range v.Strings {
				n := 21
				if kind == "Variable" {
					n = rng.Intn(43)
				}
				buf := make([]byte, n)
				rng.Read(buf)
				v.Strings[i] = string(buf)
			}
			wire, e := frugal.AppendObject(nil, v)
			if e != nil {
				b.Fatal(e)
			}
			wires[j] = wire
		}
		for _, reuse := range []bool{false, true} {
			name := "Fresh"
			if reuse {
				name = "Reuse"
			}
			b.Run(name+kind, func(b *testing.B) {
				sum := 0
				d := frugal.NewReusableDecoder()
				var reused ArchPrimAndStringSlices
				b.ResetTimer()
				for j := 0; j < b.N; j++ {
					wire := wires[j%len(wires)]
					var dst *ArchPrimAndStringSlices
					var n int
					var err error
					if reuse {
						dst = &reused
						n, err = d.DecodeObject(wire, dst)
					} else {
						dst = new(ArchPrimAndStringSlices)
						n, err = frugal.DecodeObject(wire, dst)
					}
					if err != nil || n != len(wire) {
						b.Fatal(n, err)
					}
					for _, s := range dst.Strings {
						if len(s) > 0 {
							sum += int(s[0]) + int(s[len(s)-1])
						}
					}
					dst.Strings[0] = "changed"
					grown := append(dst.Strings, "extra")
					sum += len(grown[0]) + len(grown[len(grown)-1])
				}
				eagerSum = sum
			})
		}
	}
}

// Include first reads, updates and growth of ordinary Go maps in the timed work.
func BenchmarkEagerMapUse(b *testing.B) {
	wire, err := frugal.AppendObject(nil, makeArchListOfPtrStructs(64))
	if err != nil {
		b.Fatal(err)
	}
	extras := []string{"a", "b", "c", "d", "e", "f", "g"}
	sum := 0
	b.ResetTimer()
	for j := 0; j < b.N; j++ {
		var dst ArchListOfPtrStructs
		if n, err := frugal.DecodeObject(wire, &dst); err != nil || n != len(wire) {
			b.Fatal(n, err)
		}
		for _, item := range dst.Items {
			sum += len(item.Attrs["src"]) + len(item.Attrs["cat"])
			item.Attrs["cat"] = "new"
			for _, key := range extras {
				item.Attrs[key] = item.Tags[0]
			}
			delete(item.Attrs, "src")
			sum += len(item.Attrs)
		}
	}
	eagerSum = sum
}
