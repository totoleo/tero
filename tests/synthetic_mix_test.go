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
	"bytes"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/cloudwego/frugal"
	freflect "github.com/cloudwego/frugal/internal/reflect"
)

// Exercise ownership by modifying the freshly decoded object before encoding
// it again. Each shape has its own deterministic application-like operation.
func simEdit(obj any) {
	switch v := obj.(type) {
	case *ArchSmallRPCEnvelope:
		v.Payload.Code++
		if v.Base.Extra == nil {
			v.Base.Extra = map[string]string{}
		}
		v.Base.Extra["route"] = "done"
	case *ArchStringHeavyOptional:
		*v.I2++
		*v.S1 = "seen"
	case *ArchDeepStructTree:
		v.Main.Sub1.A.Left.LeafID++
		v.Main.Sub2.B.Right.Score += 0.5
	case *ArchListOfPtrStructs:
		for i, it := range v.Items {
			v.Total += it.ID & 7
			if i%4 != 0 {
				continue
			}
			if it.Attrs == nil {
				it.Attrs = map[string]string{}
			}
			it.Attrs["cat"] = "updated"
			it.Attrs["seen"] = "1"
			it.Tags = append(it.Tags, "seen")
			*it.Rank++
		}
	case *ArchPrimAndStringSlices:
		v.I64s[len(v.I64s)-1]++
		v.Strings[0] = "seen"
		v.Strings = append(v.Strings, "added")
	case *ArchProdMapMatrix:
		v.StrListPtr["slp_1"][1].Score += 0.5
		v.I64ListPtr[500][0].Name = "seen"
		v.StrStr["k02"] = "updated"
		v.StrListStr["sl_0"] = append(v.StrListStr["sl_0"], "added")
	case *ArchScalarAndRequiredDense:
		v.F1++
		v.F11 = !v.F11
	case *ArchUltraWideSparse:
		v.SparseHigh++
		v.M02[3] = 40
	case *ArchNestedContainersAndSets:
		v.MatI64[0][0]++
		v.ListMap[0]["key"] = "value"
		v.SetStr = append(v.SetStr, "fifth")
	case *ArchBinaryPayload:
		v.Raw[0] ^= 31
		v.Raw[len(v.Raw)-1] ^= 123
	case *ArchUnionLike:
		v.AsSub.Score++
	case *ArchEmptyStruct:
	case *simShort:
		for k, row := range v.Rows {
			if k%4 == 0 && len(row) != 0 {
				row[0].ID++
				v.Rows[k] = append(row, &ArchMapVal{ID: int64(k)})
			}
		}
	case *simGroups:
		for k, row := range v.Rows {
			if k%4 == 0 && len(row) != 0 {
				row[0]["cat"] = "changed"
			}
		}
	case *simDeep:
		for _, branch := range v.Rows {
			for _, row := range branch[0][0][0][0][0][0][0] {
				if len(row) > 0 {
					row[0]["cat"] = "changed"
					break
				}
			}
		}
	default:
		panic("unknown synthetic edit")
	}
}

type simReuse struct {
	d *frugal.ReusableDecoder
	v any
}

func simTargets(frames []simFrame) []*simReuse {
	out := make([]*simReuse, len(frames))
	byType := map[reflect.Type]*simReuse{}
	for i, f := range frames {
		typ := reflect.TypeOf(f.value)
		if byType[typ] == nil {
			byType[typ] = &simReuse{frugal.NewReusableDecoder(), f.newV()}
		}
		out[i] = byType[typ]
	}
	return out
}

func simCheckWrite(f *simFrame, obj any, size int) error {
	if n := frugal.EncodedSize(obj); n != size {
		return fmt.Errorf("size %d, want %d", n, size)
	}
	buf := make([]byte, size+1)
	buf[size] = 0xDB
	n, err := frugal.EncodeObject(buf[:size:size], nil, obj)
	if err != nil || n != size || buf[size] != 0xDB {
		return fmt.Errorf("write %d/%d: %v", n, size, err)
	}
	again := f.newV()
	n, err = freflect.Decode(buf[:size], again)
	if err != nil || n != size || !reflect.DeepEqual(again, obj) {
		return fmt.Errorf("reference read %d/%d: %v", n, size, err)
	}
	return nil
}

func simCheckFrame(f *simFrame, target *simReuse) error {
	raw := bytes.Clone(f.wire)
	owned := f.newV()
	n, err := frugal.DecodeObject(raw, owned)
	if err != nil || n != len(raw) {
		return fmt.Errorf("read %d/%d: %v", n, len(raw), err)
	}
	n, err = target.d.DecodeObject(raw, target.v)
	if err != nil || n != len(raw) {
		return fmt.Errorf("reuse %d/%d: %v", n, len(raw), err)
	}
	if !bytes.Equal(raw, f.wire) {
		return fmt.Errorf("decode changed input")
	}
	for j := range raw {
		raw[j] = 0xdb
	}
	if !reflect.DeepEqual(owned, f.value) {
		return fmt.Errorf("decoded value mismatch")
	}
	if !reflect.DeepEqual(target.v, f.value) {
		return fmt.Errorf("reused value mismatch")
	}
	if err := simCheckWrite(f, f.value, f.size); err != nil {
		return err
	}
	simEdit(owned)
	if !reflect.DeepEqual(target.v, f.value) {
		return fmt.Errorf("independent result changed")
	}
	w, err := freflect.Append(nil, owned)
	if err != nil {
		return err
	}
	f.edited = len(w)
	simEdit(target.v)
	if !reflect.DeepEqual(target.v, owned) {
		return fmt.Errorf("edit mismatch with reuse")
	}
	if err := simCheckWrite(f, target.v, f.edited); err != nil {
		return err
	}
	return simCheckWrite(f, owned, f.edited)
}

// Every generated frame must pass before timing. A failed check excludes the
// profile, never the individual request that failed.
func (t *simTrace) validate() error {
	targets := simTargets(t.frames)
	for i := range t.frames {
		f := &t.frames[i]
		if err := simCheckFrame(f, targets[i]); err != nil {
			return fmt.Errorf("frame=%d %s/%s: %w", i, f.service, f.kind, err)
		}
		if f.edited > t.max {
			t.max = f.edited
		}
	}
	return nil
}

type simWorker struct {
	buf   []byte
	keep  [8]any
	reuse []*simReuse
}

func simNewWorker(t *simTrace, op string) *simWorker {
	w := &simWorker{}
	if op == "Encode" || op == "EditWrite" || op == "ReuseEdit" {
		w.buf = make([]byte, t.max)
	}
	if op == "Reuse" || op == "ReuseEdit" {
		w.reuse = simTargets(t.frames)
	}
	return w
}

func (w *simWorker) encode(obj any, want int) int {
	size := frugal.EncodedSize(obj)
	n, err := frugal.EncodeObject(w.buf[:size], nil, obj)
	if err != nil || n != size || n != want {
		panic(fmt.Sprintf("encode %d/%d: %v", n, want, err))
	}
	return n
}
func (w *simWorker) do(op string, f *simFrame, i int) int {
	switch op {
	case "Encode":
		return w.encode(f.value, f.size)
	case "Decode", "EditWrite":
		v := f.newV()
		n, err := frugal.DecodeObject(f.wire, v)
		if err != nil || n != len(f.wire) {
			panic(fmt.Sprintf("decode %d/%d: %v", n, len(f.wire), err))
		}
		w.keep[i%len(w.keep)] = v
		if op == "EditWrite" {
			simEdit(v)
			n += w.encode(v, f.edited)
		}
		return n
	case "Reuse", "ReuseEdit":
		r := w.reuse[i]
		n, err := r.d.DecodeObject(f.wire, r.v)
		if err != nil || n != len(f.wire) {
			panic(fmt.Sprintf("reuse %d/%d: %v", n, len(f.wire), err))
		}
		if op == "ReuseEdit" {
			simEdit(r.v)
			n += w.encode(r.v, f.edited)
		}
		return n
	default:
		panic("unknown operation " + op)
	}
}
func (w *simWorker) pass(op string, t *simTrace) int64 {
	var sum int64
	for i := range t.frames {
		sum += int64(w.do(op, &t.frames[i], i))
	}
	return sum
}

func simProfiles(c simConfig) []string {
	if s := os.Getenv("TERO_MIX_PROFILES"); s != "" {
		return strings.Split(s, ",")
	}
	var profiles []string
	for k := range c.Profiles {
		profiles = append(profiles, k)
	}
	sort.Strings(profiles)
	return profiles
}
func simInt(key string, defaultValue int) int {
	s := os.Getenv(key)
	if s == "" {
		return defaultValue
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < 1 {
		panic("invalid " + key)
	}
	return v
}

// One benchmark iteration is a complete block. Use ns/msg and messages/s
// when comparing workloads instead of ns/op (which is for the whole block).
func BenchmarkSyntheticMix(b *testing.B) {
	c, err := simLoad()
	if err != nil {
		b.Fatal(err)
	}
	for _, profile := range simProfiles(c) {
		b.Run(profile, func(b *testing.B) {
			t, err := simGenerate(c, profile, int64(simInt("TERO_MIX_SEED", 7301)))
			if err != nil {
				b.Fatal(err)
			}
			if err = t.validate(); err != nil {
				b.Fatal(err)
			}
			for _, op := range []string{"Encode", "Decode", "Reuse", "EditWrite", "ReuseEdit"} {
				b.Run(op, func(b *testing.B) {
					worker := simNewWorker(t, op)
					total := worker.pass(op, t)
					b.SetBytes(total)
					b.ReportAllocs()
					b.ResetTimer()
					for n := 0; n < b.N; n++ {
						if worker.pass(op, t) != total {
							b.Fatal("byte count changed")
						}
					}
					b.StopTimer()
					count := float64(b.N) * float64(len(t.frames))
					b.ReportMetric(float64(b.Elapsed().Nanoseconds())/count, "ns/msg")
					b.ReportMetric(count/b.Elapsed().Seconds(), "messages/s")
					runtime.KeepAlive(worker)
				})
			}
		})
	}
}
