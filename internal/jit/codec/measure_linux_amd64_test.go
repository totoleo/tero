//go:build linux && amd64 && gc && !android && !race && !asan && !msan && !appengine && !purego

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

package codec

import (
	"math"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/cloudwego/frugal/internal/jit/vm"
	"github.com/cloudwego/frugal/internal/opts"
	"github.com/stretchr/testify/require"
	"golang.org/x/arch/x86/x86asm"
)

type measureChild struct {
	Flag  bool     `frugal:"101,optional,bool"`
	Body  []byte   `frugal:"23,optional,binary"`
	Code  int32    `frugal:"2,optional,i32"`
	Rate  float64  `frugal:"3,optional,double"`
	Mode  testEnum `frugal:"4,optional,testEnum"`
	Label *string  `frugal:"10,optional,string"`
	Small int16    `frugal:"1,optional,i16"`
	Note  string   `frugal:"15,optional,string"`
}

func (c *measureChild) InitDefault() {
	c.Flag = true
	c.Small = -8
	c.Code = -17
	c.Rate = math.Copysign(0, -1)
	c.Mode = 1<<35 + 1
}

type measureTree struct {
	Right *measureChild `frugal:"255,optional,measureChild"`
	Text  string        `frugal:"2,default,string"`
	Left  *measureChild `frugal:"1,required,measureChild"`
	Items []int32       `frugal:"3,optional,list<i32>"`
}

func (*measureTree) InitDefault() {}

func shortMeasureProg(t *testing.T, typ reflect.Type) *encProg {
	t.Helper()
	o := opts.GetDefaultOptions()
	ir, _, err := compileEncoderIR(typ, o)
	require.NoError(t, err)
	code := emitShortMeasureX64(ir)
	require.NotEmpty(t, code)
	for len(code) > 0 {
		inst, err := x86asm.Decode(code, 64)
		require.NoError(t, err)
		require.Positive(t, inst.Len)
		require.NotZero(t, inst.Op)
		require.NotEqual(t, x86asm.CALL, inst.Op)
		if inst.Op == x86asm.MOV {
			_, store := inst.Args[0].(x86asm.Mem)
			require.False(t, store, "unexpected memory store in read-only entry")
		}
		code = code[inst.Len:]
	}
	prog, err := loadEncoder(ir, typ, o)
	require.NoError(t, err)
	require.NotZero(t, prog.sizePC)
	require.Zero(t, prog.leafPC)
	return prog
}

func TestShortMeasureTree(t *testing.T) {
	v := &measureTree{}
	prog := shortMeasureProg(t, reflect.TypeOf(*v))
	check := func() int {
		t.Helper()
		// EncodeObject(nil) always runs the original VM for this schema.
		want, err := EncodeObject(nil, nil, v)
		require.NoError(t, err)
		require.Equal(t, want, vm.Enter(prog.sizePC, unsafe.Pointer(v)))
		require.Equal(t, want, EncodedSize(v))
		require.Equal(t, want, EncodedSize(*v))
		out := make([]byte, want)
		n, err := EncodeObject(out, nil, v)
		require.NoError(t, err)
		require.Equal(t, want, n)
		_, err = EncodeObject(out[:want-1], nil, v)
		require.ErrorIs(t, err, errNoMem)
		return want
	}
	require.Equal(t, 12, check()) // nil required child emits header + STOP
	v.Left = new(measureChild)
	v.Left.InitDefault()
	require.Equal(t, 12, check())
	v.Right = v.Left // same child, two independent wire occurrences
	require.Equal(t, 16, check())
	v.Left.Mode = 1 // same low 32 bits, distinct enum default
	require.Equal(t, 30, check())
	v.Left.Rate = 0 // +0 and -0 use distinct wire bits
	require.Equal(t, 52, check())
	v.Left.Body = []byte{}
	require.Equal(t, 52, check())
	v.Items = []int32{}
	require.Equal(t, 60, check())
	label := ""
	v.Left.Label = &label
	require.Equal(t, 74, check())
	v.Left.Note, v.Left.Body = "note", []byte("new")
	v.Left.Code, v.Left.Small, v.Left.Flag = 99, 123, false
	v.Items = []int32{1, 2, 3}
	prev := check()
	label = strings.Repeat("a", 4097)
	_, err := EncodeObject(make([]byte, prev), nil, v)
	require.ErrorIs(t, err, errNoMem)
	require.Equal(t, prev+8194, check())
	v.Right = &measureChild{Rate: math.NaN()}
	v.Text = "changed"
	check()
	v.Left, v.Right = nil, nil
	check()
	require.Zero(t, EncodedSize((*measureTree)(nil)))
}

func TestShortMeasureMap(t *testing.T) {
	if emitStringMapX64 == nil {
		t.Skip("no packed string map emitter on this toolchain")
	}
	type header struct {
		Tags  map[string]string `frugal:"1,optional,map<string:string>"`
		After string            `frugal:"2,default,string"`
	}
	type envelope struct {
		Head  *header `frugal:"1,optional,header"`
		After string  `frugal:"2,default,string"`
	}
	v := &envelope{&header{After: "after map"}, "after child"}
	prog := shortMeasureProg(t, reflect.TypeOf(*v))
	check := func(fast bool) {
		t.Helper()
		want, err := EncodeObject(nil, nil, v)
		require.NoError(t, err)
		require.Equal(t, want, EncodedSize(v))
		if !fast {
			want = -1
		}
		require.Equal(t, want, vm.Enter(prog.sizePC, unsafe.Pointer(v)))
		runtime.KeepAlive(v)
	}
	check(true)
	m := make(map[string]string)
	v.Head.Tags = m
	check(false)
	for i := 0; i < 8; i++ {
		m[strings.Repeat("k", i)] = strings.Repeat("v", i*i)
		check(true)
		if i == 6 {
			m[""] = strings.Repeat("z", 4097)
			check(true)
		}
	}
	delete(m, "k")
	// The separate key/value planes visit occupied slots even after a deletion.
	version := runtime.Version()
	planes := version == "go1.20.14" || version == "go1.27.5-X:mapsplitgroup"
	check(planes)
	m["k"] = "replaced"
	check(true)
	// Go 1.26.12 grows a full group before looking for an existing key.
	// Go 1.27.5 tries to replace the key in place before growing.
	m[""] = strings.Repeat("x", 4097)
	check(planes || version == "go1.27.5")
	m["extra"] = "overflow"
	check(false)
	v.Head = nil
	check(true)
}

type measureLiteral struct {
	Text string `frugal:"1,optional,string"`
}

func (v *measureLiteral) InitDefault() { v.Text = "nonempty" }

func TestShortMeasureFallback(t *testing.T) {
	type recursive struct {
		Next *recursive `frugal:"1,optional,recursive"`
	}
	type loop struct {
		Text []string `frugal:"1,optional,list<string>"`
	}
	type flat struct {
		Code int64 `frugal:"1,required,i64"`
	}
	for _, v := range []interface{}{measureLiteral{}, recursive{}, loop{}, flat{}} {
		typ := reflect.TypeOf(v)
		prog, err := resolveEncoder(rtypeKey(typ), typ, opts.GetDefaultOptions())
		require.NoError(t, err)
		require.Zero(t, prog.sizePC)
	}
}
