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
	"math"
	"strings"
	"testing"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/cloudwego/frugal"
	fdebug "github.com/cloudwego/frugal/debug"
	freflect "github.com/cloudwego/frugal/internal/reflect"
	"github.com/stretchr/testify/require"
)

type mapWireField struct {
	key, value thrift.TType
	entries    map[string]string
}

// Apache determines all boundaries. Only top-level map iteration order can
// vary here. Keep nested lists, leaf fields and floating-point bits exact.
func readMapFields(t *testing.T, wire []byte) map[int16]mapWireField {
	t.Helper()
	buf := thrift.NewTMemoryBuffer()
	_, err := buf.Write(wire)
	require.NoError(t, err)
	p := thrift.NewTBinaryProtocolTransport(buf)
	read := func(tag thrift.TType) string {
		t.Helper()
		start := len(wire) - buf.Len()
		require.NoError(t, p.Skip(tag))
		return string(wire[start : len(wire)-buf.Len()])
	}
	fields := make(map[int16]mapWireField)
	_, err = p.ReadStructBegin()
	require.NoError(t, err)
	for {
		_, tag, id, err := p.ReadFieldBegin()
		require.NoError(t, err)
		if tag == thrift.STOP {
			break
		}
		require.EqualValues(t, thrift.MAP, tag)
		require.NotContains(t, fields, id)
		key, value, n, err := p.ReadMapBegin()
		require.NoError(t, err)
		require.True(t, n >= 0 && n <= len(wire))
		entries := make(map[string]string, n)
		for i := 0; i < n; i++ {
			k := read(key)
			require.NotContains(t, entries, k)
			entries[k] = read(value)
		}
		fields[id] = mapWireField{key, value, entries}
		require.NoError(t, p.ReadMapEnd())
		require.NoError(t, p.ReadFieldEnd())
	}
	require.NoError(t, p.ReadStructEnd())
	require.Zero(t, buf.Len())
	return fields
}

func checkMapFields(t *testing.T, src interface{}, change func()) []byte {
	t.Helper()
	n := frugal.EncodedSize(src)
	if change != nil {
		change()
	}
	ref, err := freflect.Append(nil, src)
	require.NoError(t, err)
	require.Equal(t, len(ref), n)
	want := readMapFields(t, ref)
	buf := make([]byte, n)
	wrote, err := frugal.EncodeObject(buf, nil, src)
	require.NoError(t, err)
	require.Equal(t, n, wrote)
	require.Equal(t, want, readMapFields(t, buf))
	app, err := frugal.AppendObject([]byte{0xac}, src)
	require.NoError(t, err)
	require.Len(t, app, n+1)
	require.Equal(t, byte(0xac), app[0])
	require.Equal(t, want, readMapFields(t, app[1:]))
	for cut := 0; cut < n; cut++ {
		if n > 512 && cut > 9 && cut != n/2 && cut < n-2 {
			continue
		}
		guard := bytes.Repeat([]byte{0xcc}, n+2)
		wrote, err = frugal.EncodeObject(guard[1:1+cut:1+cut], nil, src)
		require.Error(t, err, "cut %d", cut)
		require.True(t, wrote >= 0 && wrote <= cut)
		require.Equal(t, byte(0xcc), guard[0])
		require.Equal(t, bytes.Repeat([]byte{0xcc}, n+1-cut), guard[cut+1:], "cut %d", cut)
	}
	after, err := freflect.Append(nil, src)
	require.NoError(t, err)
	require.Equal(t, want, readMapFields(t, after), "source changed during encoding")
	return buf
}

func TestNativeMapValuesMatrix(t *testing.T) {
	m := makeArchProdMapMatrix()
	m.NestedStrMap = map[string]map[string]string{"outer": {"inner": "one"}}
	m.I64Ptr[100].Score = math.Float64frombits(0x7ff8000000000042)
	m.I64I64 = map[int64]int64{math.MinInt64: math.MaxInt64, 0: -1}
	checkMapFields(t, m, nil)
	delete(m.StrPtr, "sk_2")
	delete(m.I64ListPtr, 502)
	delete(m.StrI64, "si_4")
	m.I64Ptr[999] = &ArchMapVal{ID: -1}
	for i := int64(100); i < 106; i++ {
		delete(m.I64Ptr, i)
	}
	checkMapFields(t, m, nil)
	m.StrPtr["sk_2"] = nil
	m.I64ListPtr[502] = nil
	m.StrListPtr["slp_1"][1] = nil
	m.StrListStr["sl_1"] = []string{}
	m.I64Str[300] = strings.Repeat("x", 4095)
	m.I64Str[301] = strings.Repeat("y", 4096)
	checkMapFields(t, m, nil)
}

func TestNativeMapValuesShared(t *testing.T) {
	v := &ArchMapVal{ID: math.MaxInt64, Name: "old", Score: math.Copysign(0, -1)}
	m := &ArchProdMapMatrix{
		I64Ptr:     map[int64]*ArchMapVal{-1: v},
		StrPtr:     map[string]*ArchMapVal{"": v},
		I64ListPtr: map[int64][]*ArchMapVal{0: {v, v}},
		StrListPtr: map[string][]*ArchMapVal{"\x00": {v}},
		StrListStr: map[string][]string{"s": {"", "old"}},
		StrI64:     map[string]int64{"old": 1},
		I64Str:     map[int64]string{math.MinInt64: "old"},
		EnumPtr:    map[ArchEnum]*ArchMapVal{-7: v},
	}
	wire := checkMapFields(t, m, func() {
		v.ID = math.MinInt64
		v.Name = "new"
		delete(m.StrI64, "old")
		m.StrI64["new"] = math.MaxInt64
		m.I64Str[math.MinInt64] = "new"
		m.StrListStr["s"][1] = "new"
	})
	var got ArchProdMapMatrix
	n, err := frugal.DecodeObject(wire, &got)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	for i := range wire {
		wire[i] = 0xff
	}
	require.Equal(t, m, &got)
	got.I64ListPtr[0][0].Name = "changed"
	require.Equal(t, "new", got.I64ListPtr[0][1].Name)
	require.Equal(t, "new", got.StrPtr[""].Name)
	require.Equal(t, "new", v.Name)
}

func TestNativeMapValuesWidths(t *testing.T) {
	type scalar struct {
		Flag bool     `frugal:"1,default,bool"`
		Code ArchEnum `frugal:"255,required,ArchEnum"`
		Rate int16    `frugal:"256,default,i16"`
	}
	type payload struct {
		ID   int32  `frugal:"1,default,i32"`
		Body []byte `frugal:"2,default,binary"`
		Tail int64  `frugal:"3,default,i64"`
	}
	type message struct {
		Names  map[int32]string     `frugal:"1,optional,map<i32:string>"`
		Codes  map[int32]ArchEnum   `frugal:"2,optional,map<i32:ArchEnum>"`
		Flags  map[string]ArchEnum  `frugal:"3,optional,map<string:ArchEnum>"`
		States map[ArchEnum]int64   `frugal:"4,optional,map<ArchEnum:i64>"`
		Meta   map[int32]*scalar    `frugal:"5,optional,map<i32:scalar>"`
		Blobs  map[int32][]*payload `frugal:"6,optional,map<i32:list<payload>>"`
		Labels map[int64][]string   `frugal:"7,optional,map<i64:list<string>>"`
		Data   map[string]*payload  `frugal:"8,optional,map<string:payload>"`
	}
	obj := &payload{-5, []byte{1, 2, 3}, math.MaxInt64}
	m := &message{
		Names:  map[int32]string{math.MinInt32: "\xff", math.MaxInt32: ""},
		Codes:  map[int32]ArchEnum{-1: math.MinInt32, 0: math.MaxInt32},
		Flags:  map[string]ArchEnum{"x": -1, "": 2},
		States: map[ArchEnum]int64{math.MinInt32: math.MinInt64, math.MaxInt32: math.MaxInt64},
		Meta:   map[int32]*scalar{-7: {true, -9, -10}, 0: {}},
		Blobs:  map[int32][]*payload{-5: {obj}, 9: {}},
		Labels: map[int64][]string{0: {"a", "", "b"}},
		Data:   map[string]*payload{"data": obj},
	}
	wire := checkMapFields(t, m, func() { obj.Body[0] = 0xf9 })
	obj.Body[0] = 0
	var got message
	n, err := frugal.DecodeObject(wire, &got)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, []byte{0xf9, 2, 3}, got.Data["data"].Body)
	got.Data["data"].Body[0] = 0
	require.Equal(t, byte(0xf9), got.Blobs[-5][0].Body[0])
}

// These values share Go storage shapes with lists or pointers to structs,
// but use distinct Thrift tags and, for sets, duplicate checks.
func TestNativeMapValuesFallback(t *testing.T) {
	type message struct {
		Lists map[string][]string           `frugal:"1,default,map<string:list<string>>"`
		Sets  map[string][]string           `frugal:"2,default,map<string:set<string>>"`
		Rows  map[int32][]map[string]string `frugal:"3,default,map<i32:list<map<string:string>>>"`
	}
	m := &message{
		Lists: map[string][]string{"x": {"a", "a"}},
		Sets:  map[string][]string{"x": {"a", "b"}},
		Rows:  map[int32][]map[string]string{1: {{"k": "v"}, {}}},
	}
	checkMapFields(t, m, nil)
	// The reflection backend does not enforce set uniqueness.
	if fdebug.GetStats().Memory.Count > 0 {
		m.Sets["x"] = m.Lists["x"]
		_, err := frugal.EncodeObject(make([]byte, frugal.EncodedSize(m)), nil, m)
		require.Error(t, err)
	}
}

func TestNativeMapValuesScalars(t *testing.T) {
	// Two entries exercise the stride, including padding after a 32-bit value.
	type message struct {
		Tiny  map[int32]int32    `frugal:"1,default,map<i32:i32>"`
		Ints  map[int64]int32    `frugal:"2,default,map<i64:i32>"`
		Sizes map[string]int32   `frugal:"3,default,map<string:i32>"`
		Cost  map[int32]float64  `frugal:"4,default,map<i32:double>"`
		Rate  map[int64]float64  `frugal:"5,default,map<i64:double>"`
		Score map[string]float64 `frugal:"6,default,map<string:double>"`
	}
	m := &message{
		Tiny:  map[int32]int32{math.MinInt32: math.MaxInt32, 0: -1},
		Ints:  map[int64]int32{math.MaxInt64: -3, -7: 9},
		Sizes: map[string]int32{"xx": math.MinInt32, "": math.MaxInt32},
		Cost:  map[int32]float64{1: math.SmallestNonzeroFloat64, -7: math.Inf(-1)},
		Rate:  map[int64]float64{-5: math.MaxFloat64, math.MaxInt64: 0.25},
		Score: map[string]float64{"n": math.Float64frombits(0x7ff8000000000042), "": math.Copysign(0, -1)},
	}
	checkMapFields(t, m, nil)
}
