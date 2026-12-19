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
	"strings"
	"testing"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/cloudwego/frugal"
	"github.com/stretchr/testify/require"
)

// Two consecutive sequences separate the parent and child map descriptors.
// The final two maps have the same Go type, but different wire element tags.
type nestedPlanRecord struct {
	Values map[int64][][]map[int16]int16  `frugal:"1,required,map<i64:list<list<map<i16:i16>>>>"`
	Lists  map[int64][]map[string][]int32 `frugal:"2,default,map<i64:list<map<string:list<i32>>>>"`
	Sets   map[int64][]map[string][]int32 `frugal:"3,default,map<i64:list<map<string:set<i32>>>>"`
}

func TestNestedMapPlan(t *testing.T) {
	v := nestedPlanRecord{
		Values: map[int64][][]map[int16]int16{4: {{{5: -9}, {}, {6: 7}}, {}}},
		Lists:  map[int64][]map[string][]int32{1: {{"k": {3, 3}}}},
		Sets:   map[int64][]map[string][]int32{1: {{"k": {3, 5}}}},
	}
	mem := thrift.NewTMemoryBuffer()
	p := thrift.NewTBinaryProtocolTransport(mem)
	must := func(e error) { t.Helper(); require.NoError(t, e) }
	must(p.WriteStructBegin("record"))
	must(p.WriteFieldBegin("Values", thrift.MAP, 1))
	must(p.WriteMapBegin(thrift.I64, thrift.LIST, 1))
	must(p.WriteI64(4))
	must(p.WriteListBegin(thrift.LIST, 2))
	for _, seq := range v.Values[4] {
		must(p.WriteListBegin(thrift.MAP, len(seq)))
		for _, m := range seq {
			must(p.WriteMapBegin(thrift.I16, thrift.I16, len(m)))
			for k, x := range m {
				must(p.WriteI16(k))
				must(p.WriteI16(x))
			}
			must(p.WriteMapEnd())
		}
		must(p.WriteListEnd())
	}
	must(p.WriteListEnd())
	must(p.WriteMapEnd())
	must(p.WriteFieldEnd())
	for i, tag := range []thrift.TType{thrift.LIST, thrift.SET} {
		must(p.WriteFieldBegin("child", thrift.MAP, int16(i+2)))
		must(p.WriteMapBegin(thrift.I64, thrift.LIST, 1))
		must(p.WriteI64(1))
		must(p.WriteListBegin(thrift.MAP, 1))
		must(p.WriteMapBegin(thrift.STRING, tag, 1))
		must(p.WriteString("k"))
		if i == 0 {
			must(p.WriteListBegin(thrift.I32, 2))
			must(p.WriteI32(3))
			must(p.WriteI32(3))
			must(p.WriteListEnd())
		} else {
			must(p.WriteSetBegin(thrift.I32, 2))
			must(p.WriteI32(3))
			must(p.WriteI32(5))
			must(p.WriteSetEnd())
		}
		must(p.WriteMapEnd())
		must(p.WriteListEnd())
		must(p.WriteMapEnd())
		must(p.WriteFieldEnd())
	}
	must(p.WriteFieldStop())
	must(p.WriteStructEnd())
	wire := mem.Bytes()
	buf := make([]byte, frugal.EncodedSize(&v))
	n, err := frugal.EncodeObject(buf, nil, &v)
	must(err)
	require.Equal(t, len(wire), n)
	require.Equal(t, wire, buf)
	out, err := frugal.AppendObject(nil, &v)
	must(err)
	require.Equal(t, wire, out)
	var got nestedPlanRecord
	n, err = frugal.DecodeObject(append(buf, 0), &got)
	must(err)
	require.Equal(t, len(wire), n)
	require.Equal(t, v, got)
	for i := range wire {
		_, err = frugal.DecodeObject(wire[:i], new(nestedPlanRecord))
		require.Error(t, err, "cut %d", i)
	}
	d := frugal.NewReusableDecoder()
	for i := 0; i < 3; i++ {
		n, err = d.DecodeObject(wire, &got)
		must(err)
		require.Equal(t, len(wire), n)
		require.Equal(t, v, got)
	}
}

type integerMaps struct {
	I16  map[int64][]map[int16]int16       `frugal:"1,required,map<i64:list<map<i16:i16>>>"`
	I32  map[int64][]map[int32]int32       `frugal:"2,default,map<i64:list<map<i32:i32>>>"`
	I64  map[int64][]map[int64]int64       `frugal:"3,default,map<i64:list<map<i64:i64>>>"`
	Enum map[int64][]map[ArchEnum]ArchEnum `frugal:"4,default,map<i64:list<map<ArchEnum:ArchEnum>>>"`
}

func TestNestedIntegerMaps(t *testing.T) {
	v := &integerMaps{
		I16:  map[int64][]map[int16]int16{1: {{-32768: 32767}, {}, {1: -1}}},
		I32:  map[int64][]map[int32]int32{2: {{-1 << 31: 1<<31 - 1}}},
		I64:  map[int64][]map[int64]int64{3: {{-1 << 63: 1<<63 - 1}}},
		Enum: map[int64][]map[ArchEnum]ArchEnum{4: {{-5: -8}}},
	}
	for i := int16(0); i < 12; i++ {
		v.I16[1][2][i] = -i
	}
	wire, err := frugal.AppendObject(nil, v)
	require.NoError(t, err)
	require.Equal(t, frugal.EncodedSize(v), len(wire))
	var out integerMaps
	n, err := frugal.DecodeObject(wire, &out)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, v, &out)
	kept := out.I16[1][0]
	kept[7] = 10
	require.Empty(t, out.I16[1][1])
	for i := range wire {
		_, err = frugal.DecodeObject(wire[:i], new(integerMaps))
		require.Error(t, err, "cut %d", i)
	}
	for i := 0; i < 8; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			for j := 0; j < 50; j++ {
				buf := make([]byte, frugal.EncodedSize(v))
				n, err := frugal.EncodeObject(buf, nil, v)
				require.NoError(t, err)
				require.Equal(t, len(wire), n)
				var got integerMaps
				n, err = frugal.DecodeObject(buf, &got)
				require.NoError(t, err)
				require.Equal(t, len(buf), n)
				require.Equal(t, v, &got)
			}
		})
	}
	t.Cleanup(func() {
		runtime.GC()
		require.Equal(t, map[int16]int16{-32768: 32767, 7: 10}, kept)
	})
}

type nestedInt16 struct {
	Data map[int64][]map[int16]int16 `frugal:"1,default,map<i64:list<map<i16:i16>>>"`
}

func BenchmarkNestedMapPlan(b *testing.B) {
	items := make([]map[int16]int16, 128)
	for i := range items {
		items[i] = map[int16]int16{int16(i): -7}
	}
	v := &nestedInt16{map[int64][]map[int16]int16{4: items}}
	wire, err := frugal.AppendObject(nil, v)
	require.NoError(b, err)
	var got nestedInt16
	n, err := frugal.DecodeObject(wire, &got)
	require.NoError(b, err)
	require.Equal(b, len(wire), n)
	require.Equal(b, v, &got)
	b.Run("Encode", func(b *testing.B) {
		dst := make([]byte, len(wire))
		b.ReportAllocs()
		b.SetBytes(int64(len(wire)))
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			size := frugal.EncodedSize(v)
			if n, err := frugal.EncodeObject(dst[:size], nil, v); err != nil || n != len(wire) {
				b.Fatal(n, err)
			}
		}
	})
	b.Run("Decode", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(wire)))
		for i := 0; i < b.N; i++ {
			if n, err := frugal.DecodeObject(wire, new(nestedInt16)); err != nil || n != len(wire) {
				b.Fatal(n, err)
			}
		}
	})
}

func TestNestedMapHeaders(t *testing.T) {
	// Two copies of the same key. The last value must win.
	wire := []byte{
		13, 0, 1, 10, 15, 0, 0, 0, 1,
		0, 0, 0, 0, 0, 0, 0, 4,
		13, 0, 0, 0, 1,
		6, 6, 0, 0, 0, 2,
		0, 1, 0, 2, 0, 1, 0xff, 0xff, 0,
	}
	var out nestedInt16
	n, err := frugal.DecodeObject(wire, &out)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, map[int16]int16{1: -1}, out.Data[4][0])
	for _, offset := range []int{22, 23, 24, 27} {
		bad := append([]byte(nil), wire...)
		bad[offset] = 0xff
		_, err = frugal.DecodeObject(bad, new(nestedInt16))
		require.Error(t, err, "offset %d", offset)
	}
}

type mixedMapLists struct {
	Labels []map[string]string         `frugal:"1,required,list<map<string:string>>"`
	Items  [][]map[int32]*ContractItem `frugal:"2,default,list<list<map<i32:ContractItem>>>"`
	Enums  []map[ArchEnum]ArchEnum     `frugal:"3,default,list<map<ArchEnum:ArchEnum>>"`
	After  string                      `frugal:"4,required,string"`
}

func TestNestedMapListReuse(t *testing.T) {
	v := mixedMapLists{
		Labels: []map[string]string{{"key": strings.Repeat("a", 2048)}, {"key": strings.Repeat("b", 2048)}, {}, {"abc": "def"}},
		Items:  [][]map[int32]*ContractItem{{{3: {ID: -2}}, {}, {4: {ID: 1}}}, {}},
		Enums:  []map[ArchEnum]ArchEnum{{-3: -9}, {1: 2}},
		After:  "must survive slab refill",
	}
	wire, err := frugal.AppendObject(nil, &v)
	require.NoError(t, err)
	require.Equal(t, len(wire), frugal.EncodedSize(&v))
	d := frugal.NewReusableDecoder()
	var out mixedMapLists
	for i := 0; i < 4; i++ {
		n, err := d.DecodeObject(append(wire, 0), &out)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Equal(t, v, out)
		_, err = d.DecodeObject(wire[:len(wire)-4], &out)
		require.Error(t, err)
	}
	var owned mixedMapLists
	n, err := frugal.DecodeObject(wire, &owned)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	for i := range wire {
		wire[i] = 0
	}
	runtime.GC()
	require.Equal(t, v, owned)
}

type mapChildRecord struct {
	ByID   map[int64][]*ArchMapVal    `frugal:"1,default,map<i64:list<ArchMapVal>>"`
	ByName map[string][]*ArchMapVal   `frugal:"2,default,map<string:list<ArchMapVal>>"`
	ByEnum map[ArchEnum][]*ArchMapVal `frugal:"3,default,map<ArchEnum:list<ArchMapVal>>"`
}

func TestMapChildBlock(t *testing.T) {
	src := &mapChildRecord{
		ByID:   make(map[int64][]*ArchMapVal),
		ByName: make(map[string][]*ArchMapVal),
		ByEnum: make(map[ArchEnum][]*ArchMapVal),
	}
	for i, n := range []int{0, 1, 2, 1, 2, 3, 1, 5, 2, 2, 0, 1} {
		list := make([]*ArchMapVal, n)
		for j := range list {
			list[j] = &ArchMapVal{ID: int64(10*i + j), Name: fmt.Sprintf("child-%d-%d", i, j)}
		}
		src.ByID[int64(i)] = list
		src.ByName[fmt.Sprint(i)] = list
		src.ByEnum[ArchEnum(i)] = list
	}
	wire := make([]byte, frugal.EncodedSize(src))
	n, err := frugal.EncodeObject(wire, nil, src)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	got := new(mapChildRecord)
	n, err = frugal.DecodeObject(wire, got)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, src, got)
	held := got.ByID[2][1]
	got.ByID[2][0].Name = "changed"
	got.ByID[2] = append(got.ByID[2], &ArchMapVal{})
	got.ByID[2][1] = nil
	delete(got.ByID, 2)
	require.Equal(t, src.ByName, got.ByName)
	require.Equal(t, src.ByEnum, got.ByEnum)
	for k, v := range got.ByID {
		require.Equal(t, src.ByID[k], v)
	}
	got = nil
	runtime.GC()
	require.Equal(t, src.ByID[2][1], held)

	dec := frugal.NewReusableDecoder()
	dst := new(mapChildRecord)
	for pass := 0; pass < 3; pass++ {
		n, err = dec.DecodeObject(wire, dst)
		require.NoError(t, err)
		require.Equal(t, len(wire), n)
		require.Equal(t, src, dst)
		dst.ByID[1][0].Name = "dirty"
	}
}
