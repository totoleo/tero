/*
 * Copyright 2022 CloudWeGo Authors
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
package regression

import (
	"encoding/binary"
	"math"
	"reflect"
	"testing"

	"github.com/cloudwego/frugal"
)

func TestReusableDecoderOverlappingDestinationSlices(t *testing.T) {
	type record struct {
		A []string `frugal:"1,optional,list<string>"`
		B []string `frugal:"2,optional,list<string>"`
	}
	in := &record{A: []string{"a0", "a1"}, B: []string{"b0", "b1"}}
	buf := make([]byte, frugal.EncodedSize(in))
	if _, err := frugal.EncodeObject(buf, nil, in); err != nil {
		t.Fatal(err)
	}
	var want record
	if _, err := frugal.DecodeObject(buf, &want); err != nil {
		t.Fatal(err)
	}
	shared := make([]string, 4)
	out := record{A: shared[:2:3], B: shared[1:3:4]}
	if _, err := frugal.NewReusableDecoder().DecodeObject(buf, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, out) {
		t.Errorf("regular=%+v reused=%+v", want, out)
	}
}

func TestReusableDecoderNaNMapKeyThenOrdinaryKey(t *testing.T) {
	type msg struct {
		Values map[float64]int32 `frugal:"1,required,map<double:i32>"`
	}
	inputs := []*msg{
		{Values: map[float64]int32{math.NaN(): 9, 1.75: 11}},
		{Values: map[float64]int32{2.5: 22}},
	}
	decoder := frugal.NewReusableDecoder()
	var got msg
	for step, in := range inputs {
		wire := make([]byte, frugal.EncodedSize(in))
		if n, err := frugal.EncodeObject(wire, nil, in); err != nil || n != len(wire) {
			t.Fatalf("step %d: encode n=%d err=%v", step, n, err)
		}
		var reference msg
		if n, err := frugal.DecodeObject(wire, &reference); err != nil || n != len(wire) {
			t.Fatalf("step %d: ordinary decode n=%d err=%v", step, n, err)
		}
		if n, err := decoder.DecodeObject(wire, &got); err != nil || n != len(wire) {
			t.Fatalf("step %d: reuse decode n=%d err=%v", step, n, err)
		}
		if len(got.Values) != len(reference.Values) {
			t.Errorf("step %d: ordinary=%v reuse=%v", step, reference.Values, got.Values)
		}
		for k, v := range reference.Values {
			if !math.IsNaN(k) && got.Values[k] != v {
				t.Errorf("step %d: key %g got=%d want=%d", step, k, got.Values[k], v)
			}
		}
	}
}

func TestRepeatedMapField(t *testing.T) {
	type msg struct {
		Tags map[string]string `frugal:"1,optional,map<string:string>"`
	}
	first := &msg{Tags: map[string]string{"selected": "first"}}
	last := &msg{Tags: map[string]string{"other": "last"}}
	wire := make([]byte, frugal.EncodedSize(first)+frugal.EncodedSize(last)-1)
	firstLen, err := frugal.EncodeObject(wire, nil, first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := frugal.EncodeObject(wire[firstLen-1:], nil, last); err != nil {
		t.Fatal(err)
	}
	var full, projected msg
	n, fullErr := frugal.DecodeObject(wire, &full)
	mask := frugal.NewFieldMask(nil, frugal.WithFullFrameScan(), frugal.WithMapKeys(1, "selected"))
	m, projErr := frugal.DecodeProjected(wire, &projected, mask)
	if fullErr != nil || projErr != nil || n != len(wire) || m != n {
		t.Fatalf("wire=%d full=(%d, %v), projection=(%d, %v)", len(wire), n, fullErr, m, projErr)
	}
	if val, ok := projected.Tags["selected"]; ok {
		t.Errorf("projected retained %q from the first occurrence, full=%v; projection=%v", val, full.Tags, projected.Tags)
	}
}

func TestProjectedSelectedKeyLatestInMap(t *testing.T) {
	type msg struct {
		Tags map[string]string `frugal:"1,optional,map<string:string>"`
	}
	wire := []byte{13, 0, 1, 11, 11, 0, 0, 0, 2}
	for _, s := range []string{"k", "before", "k", "after"} {
		wire = binary.BigEndian.AppendUint32(wire, uint32(len(s)))
		wire = append(wire, s...)
	}
	wire = append(wire, 0)
	var projected msg
	mask := frugal.NewFieldMask(nil, frugal.WithFullFrameScan(), frugal.WithMapKeys(1, "k"))
	n, err := frugal.DecodeProjected(wire, &projected, mask)
	if err != nil || n != len(wire) || projected.Tags["k"] != "after" {
		t.Fatalf("wire=%d projection=(%d,%v,%v)", len(wire), n, err, projected.Tags)
	}
}
