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
	"crypto/sha256"
	"reflect"
	"sort"
	"testing"
)

func TestSyntheticSchedule(t *testing.T) {
	cfg, err := simConfigFrom(simDefault)
	if err != nil {
		t.Fatal(err)
	}
	gen := func(name string, seed int64) *simTrace {
		trace, e := simGenerate(cfg, name, seed)
		if e != nil {
			t.Fatal(e)
		}
		if len(trace.frames) != cfg.Batch {
			t.Fatal("batch size")
		}
		return trace
	}
	a := gen("Fleet", 7301)
	counts := map[string]int{}
	kinds := map[string]int{}
	for _, f := range a.frames {
		counts[f.service]++
		kinds[f.kind]++
	}
	if !reflect.DeepEqual(counts, map[string]int{"Gateway": 600, "Feed": 300, "Batch": 100}) || len(kinds) != 15 {
		t.Fatal(counts, kinds)
	}
	if gen("Fleet", 7301).digest != a.digest || gen("Fleet", 7302).digest == a.digest {
		t.Fatal("seed reproducibility")
	}
	bag := func(x *simTrace) []string {
		var out []string
		for _, f := range x.frames {
			h := sha256.Sum256(f.wire)
			out = append(out, f.kind+string(h[:]))
		}
		sort.Strings(out)
		return out
	}
	b := gen("Burst", 7301)
	if !reflect.DeepEqual(bag(a), bag(b)) || a.digest == b.digest {
		t.Fatal("burst ordering changed the workload")
	}
	c := gen("Evolved", 7301)
	evolved := 0
	for i, f := range c.frames {
		if f.evolved {
			evolved++
		}
		if !reflect.DeepEqual(f.value, a.frames[i].value) || f.evolved == bytes.Equal(f.wire, a.frames[i].wire) {
			t.Fatal(i)
		}
	}
	if evolved != 200 {
		t.Fatal(evolved)
	}
	for name, n := range map[string]int{"Plus1": 10, "Plus5": 50, "Plus20": 200} {
		x := gen(name, 7301)
		var k int
		for _, f := range x.frames {
			if f.service == "Nested" {
				k++
			}
		}
		if k != n {
			t.Fatal(name, k)
		}
	}
}
func TestSyntheticCompatibility(t *testing.T) {
	c, err := simConfigFrom(simDefault)
	if err != nil {
		t.Fatal(err)
	}
	c.Batch = 100
	for _, name := range []string{"Fleet", "Evolved", "Nested", "Churn"} {
		t.Run(name, func(t *testing.T) {
			x, e := simGenerate(c, name, 227)
			if e != nil {
				t.Fatal(e)
			}
			if e = x.validate(); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestSyntheticWeights(t *testing.T) {
	if got := simQuotas(simWeights{"a": 1, "b": 1, "c": 1}, 5); !reflect.DeepEqual(got, []string{"a", "a", "b", "b", "c"}) {
		t.Fatal(got)
	}
	for _, input := range [][]byte{
		bytes.Replace(simDefault, []byte(`"Gateway": 60,`), []byte(`"Gateway": -1,`), 1),
		bytes.Replace(simDefault, []byte("SmallRPCEnvelope"), []byte("unrecognized"), 1),
		bytes.Replace(simDefault, []byte("weights"), []byte("typo"), 1),
		bytes.Replace(simDefault, []byte("1000"), []byte("0"), 1),
		append(bytes.Clone(simDefault), 'x'),
	} {
		if _, e := simConfigFrom(input); e == nil {
			t.Fatal("invalid weights accepted")
		}
	}
}
func TestSyntheticSpread(t *testing.T) {
	cfg, err := simConfigFrom(simDefault)
	if err != nil {
		t.Fatal(err)
	}
	normal, err := simGenerate(cfg, "Fleet", 7301)
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Profiles["Fleet"]
	p.SpreadAttrs = true
	cfg.Profiles["Varied"] = p
	varied, err := simGenerate(cfg, "Varied", 7301)
	if err != nil {
		t.Fatal(err)
	}
	histogram := map[int]int{}
	for i, f := range varied.frames {
		other := normal.frames[i]
		if f.kind != other.kind || f.service != other.service || f.size != other.size {
			t.Fatalf("frame %d changed order or length", i)
		}
		a, ok := f.value.(*ArchListOfPtrStructs)
		if !ok {
			if !bytes.Equal(f.wire, other.wire) {
				t.Fatalf("unrelated frame %d changed", i)
			}
			continue
		}
		b := other.value.(*ArchListOfPtrStructs)
		diff := 0
		for j, row := range a.Items {
			orig := b.Items[j].Attrs
			if (row.Attrs == nil) != (orig == nil) {
				t.Fatal("presence changed", i, j)
			}
			if orig != nil {
				histogram[len(row.Attrs)]++
			}
			diff += len(row.Attrs) - len(orig)
		}
		if diff != 0 {
			t.Fatal("entry count changed", i)
		}
	}
	for _, n := range []int{0, 1, 2, 3, 4, 10} {
		if histogram[n] == 0 {
			t.Fatal(histogram)
		}
	}
	if err = varied.validate(); err != nil {
		t.Fatal(err)
	}
}
