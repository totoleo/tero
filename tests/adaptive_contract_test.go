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
	"encoding/binary"
	"fmt"
	"github.com/cloudwego/frugal"
	freflect "github.com/cloudwego/frugal/internal/reflect"
	"github.com/stretchr/testify/require"
	"math"
	"strings"
	"testing"
)

type adaptiveFields struct {
	A     map[string]string `frugal:"1,optional,map<string:string>"`
	B     map[string]string `frugal:"2,optional,map<string:string>"`
	C     map[string]string `frugal:"3,optional,map<string:string>"`
	Value int64             `frugal:"5,required,i64"`
}

type adaptiveRows struct {
	Rows []*adaptiveFields             `frugal:"1,default,list<adaptiveFields>"`
	Deep map[int32][]map[string]string `frugal:"9,default,map<i32:list<map<string:string>>>"`
}

func TestAdaptiveFieldPredictions(t *testing.T) {
	// Reuse the schema, never the key sets or values of a previous call.
	for _, step := range []int{0, 1, 2, 3, 7, 16, 33, 64} {
		v := adaptiveRows{Deep: map[int32][]map[string]string{1: {}}}
		for j := 0; j < 83; j++ {
			k := 0
			if step > 0 {
				k = j / step
			}
			ka, kb := fmt.Sprint(k%2), fmt.Sprint(k%3)
			a := map[string]string{"": fmt.Sprint(j), ka: ""}
			b := map[string]string{"\x00": "v" + kb, "b" + kb: fmt.Sprint(j)}
			c := map[string]string{"a": "c", "b": fmt.Sprint(j)}
			if j == 4 {
				b = nil
			}
			if j == 5 {
				a = map[string]string{}
			}
			if j == 12 {
				a[strings.Repeat("a", 33)] = "x"
				delete(a, ka)
			}
			if j == 17 {
				a["extra"] = "another"
			}
			if j == 18 {
				c = map[string]string{"a": "one"}
			}
			if j >= 20 && j < 40 {
				b = map[string]string{"": fmt.Sprint(j), "x" + fmt.Sprint(j): "other"}
			}
			v.Rows = append(v.Rows, &adaptiveFields{a, b, c, int64(j)})
			v.Deep[1] = append(v.Deep[1], c, a)
		}
		n := frugal.EncodedSize(&v)
		v.Rows[3].A[""] = "*"
		// Same length, new value. The writer must observe the change.
		buf := make([]byte, n+1)
		buf[n] = 0xfe
		wrote, err := frugal.EncodeObject(buf[:n:n], nil, &v)
		require.NoError(t, err)
		require.Equal(t, n, wrote)
		require.Equal(t, byte(0xfe), buf[n])
		appended, err := frugal.AppendObject([]byte{42}, &v)
		require.NoError(t, err)
		require.Equal(t, byte(42), appended[0])
		require.Len(t, appended, n+1)
		for _, wire := range [][]byte{buf[:n], appended[1:]} {
			var got adaptiveRows
			used, err := freflect.Decode(wire, &got)
			require.NoError(t, err)
			require.Equal(t, n, used)
			require.Equal(t, v, got)
		}
		for _, end := range []int{0, 1, n / 2, n - 1} {
			short := bytes.Repeat([]byte{0xa5}, n+1)
			_, err := frugal.EncodeObject(short[:end:end], nil, &v)
			require.Error(t, err)
			require.Equal(t, byte(0xa5), short[end])
		}
	}
}

type adaptiveChildren struct {
	Items map[int32][]*ArchMapVal `frugal:"1,default,map<i32:list<ArchMapVal>>"`
	End   int64                   `frugal:"2,required,i64"`
}

func TestAdaptiveChildren(t *testing.T) {
	d := frugal.NewReusableDecoder()
	var reused adaptiveChildren
	var keep []*adaptiveChildren
	for _, n := range []int{1, 2, 4, 0, 17, 2} {
		v := adaptiveChildren{Items: make(map[int32][]*ArchMapVal), End: -5}
		for j, k := range []int32{math.MinInt32, -2, 0, 5, math.MaxInt32} {
			l := make([]*ArchMapVal, n)
			for i := range l {
				l[i] = &ArchMapVal{ID: int64(k), Name: fmt.Sprintf("name%d-%d", j, i), Score: float64(i) / 3}
			}
			v.Items[k] = l
		}
		wire, err := freflect.Append(nil, &v)
		require.NoError(t, err)
		require.Equal(t, len(wire), frugal.EncodedSize(&v))
		out, err := frugal.AppendObject(nil, &v)
		require.NoError(t, err)
		var cross adaptiveChildren
		r, err := freflect.Decode(out, &cross)
		require.NoError(t, err)
		require.Equal(t, len(wire), r)
		require.Equal(t, v, cross)
		normal := new(adaptiveChildren)
		used, err := frugal.DecodeObject(wire, normal)
		require.NoError(t, err)
		require.Equal(t, len(wire), used)
		used, err = d.DecodeObject(wire, &reused)
		require.NoError(t, err)
		require.Equal(t, len(wire), used)
		for j := range wire {
			wire[j] = 0xff
		}
		require.Equal(t, v, *normal)
		require.Equal(t, v, reused)
		require.NotNil(t, normal.Items[0])
		if n > 0 {
			reused.Items[0][0].Name = "modified"
			reused.Items[0] = append(reused.Items[0], &ArchMapVal{ID: 42})
			require.Equal(t, v.Items[5], reused.Items[5])
			require.Equal(t, v, *normal)
			keep = append(keep, normal)
		}
	}
	for _, x := range keep {
		require.Equal(t, "name2-0", x.Items[0][0].Name)
	}
}

func TestAdaptiveChildrenRecovery(t *testing.T) {
	x := &adaptiveChildren{Items: map[int32][]*ArchMapVal{-1: {{ID: 1, Name: "abc"}, {ID: 2, Name: "x"}}}, End: 42}
	frame, err := freflect.Append(nil, x)
	require.NoError(t, err)
	dec := frugal.NewReusableDecoder()
	var got adaptiveChildren
	bad := func(wire []byte) {
		_, err := frugal.DecodeObject(wire, new(adaptiveChildren))
		require.Error(t, err)
		_, err = dec.DecodeObject(wire, &got)
		require.Error(t, err)
		n, err := dec.DecodeObject(frame, &got)
		require.NoError(t, err)
		require.Equal(t, len(frame), n)
		require.Equal(t, x, &got)
	}
	for i := range frame {
		bad(frame[:i:i])
	}
	// Field header, map header, i32 key and list element type.
	for _, count := range []uint32{0xffffffff, 0x80000000, 0x7fffffff} {
		b := bytes.Clone(frame)
		binary.BigEndian.PutUint32(b[3+6+4+1:], count)
		bad(b)
	}
}

// Different map element types share the outer loop, but keep their own
// Thrift tags, duplicate rules and decoding programs.
func TestAdaptiveMapGroups(t *testing.T) {
	type message struct {
		Small   map[int32][]map[int16]int16          `frugal:"1,default,map<i32:list<map<i16:i16>>>"`
		Groups  map[int32][]map[string]string        `frugal:"2,default,map<i32:list<map<string:string>>>"`
		Parents map[int32][]map[string][]*ArchMapVal `frugal:"3,default,map<i32:list<map<string:list<ArchMapVal>>>>"`
	}
	v := message{
		Small:   map[int32][]map[int16]int16{1: {{1: 3, -2: 7}, {}}, 0: {}},
		Groups:  map[int32][]map[string]string{math.MinInt32: {{"a": "-", "b": "+"}}, math.MaxInt32: {}, 1: {{}, {"a": "", "b": "x"}}},
		Parents: map[int32][]map[string][]*ArchMapVal{-1: {{"a": {{ID: 1, Name: "first"}, {ID: 2, Name: "second"}}}}},
	}
	frame, err := freflect.Append(nil, &v)
	require.NoError(t, err)
	require.Equal(t, len(frame), frugal.EncodedSize(&v))
	app, err := frugal.AppendObject([]byte("abc"), &v)
	require.NoError(t, err)
	require.Equal(t, "abc", string(app[:3]))
	var ref message
	n, err := freflect.Decode(app[3:], &ref)
	require.NoError(t, err)
	require.Equal(t, len(frame), n)
	require.Equal(t, v, ref)
	var plain, reused message
	dec := frugal.NewReusableDecoder()
	for j := range frame {
		_, err := dec.DecodeObject(frame[:j:j], &reused)
		require.Error(t, err)
	}
	for i := 0; i < 2; i++ {
		buf := bytes.Clone(frame)
		n, err = dec.DecodeObject(buf, &reused)
		require.NoError(t, err)
		require.Equal(t, len(frame), n)
		for i := range buf {
			buf[i] = 0xff
		}
		require.Equal(t, v, reused)
		reused.Groups[1][0]["insert"] = "changed"
		require.Empty(t, reused.Groups[1][1]["insert"])
		reused.Groups[1] = append(reused.Groups[1], map[string]string{"z": "next"})
	}
	_, err = frugal.DecodeObject(frame, &plain)
	require.NoError(t, err)
	require.Equal(t, v, plain)
}

func TestAdaptiveSiblingLists(t *testing.T) {
	type nested struct {
		Rows [][]map[string]string `frugal:"1,default,list<list<map<string:string>>>"`
	}
	var v nested
	for i := 0; i < 96; i++ {
		key := fmt.Sprintf("k%d", i%2)
		if i >= 20 && i < 46 {
			key = fmt.Sprintf("other%d", i)
		}
		if i == 49 {
			key = strings.Repeat("z", 33)
		}
		v.Rows = append(v.Rows, []map[string]string{{key: fmt.Sprint(i), "": fmt.Sprintf("item-%d", i)}})
	}
	size := frugal.EncodedSize(&v)
	v.Rows[0][0]["k0"] = "x"
	buf := make([]byte, size)
	n, err := frugal.EncodeObject(buf, nil, &v)
	require.NoError(t, err)
	require.Equal(t, size, n)
	var got nested
	used, err := freflect.Decode(buf, &got)
	require.NoError(t, err)
	require.Equal(t, size, used)
	require.Equal(t, v, got)
}
