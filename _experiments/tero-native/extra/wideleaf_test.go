//go:build (arm64 || amd64) && !race

package codec

import (
	"bytes"
	"github.com/cloudwego/frugal/internal/defs"
	"github.com/stretchr/testify/require"
	"math"
	"reflect"
	"runtime"
	"testing"
	"unsafe"
)

type trialWB struct {
	X float64 `frugal:"258,default,double"`
	V string  `frugal:"11,required,string"`
	Y int64   `frugal:"3000,default,i64"`
}
type trialWM struct {
	A int64   `frugal:"1,default,i64"`
	V string  `frugal:"2,default,string"`
	B float64 `frugal:"3,required,double"`
}
type trialWE struct {
	V string  `frugal:"12,default,string"`
	B float64 `frugal:"5,required,double"`
	A int64   `frugal:"1,default,i64"`
}
type trialBlob struct {
	V []byte `frugal:"2,default,binary"`
	A int64  `frugal:"1,default,i64"`
	B int64  `frugal:"3,default,i64"`
}

func TestWideLeafProbe(t *testing.T) {
	for _, n := range []int{0, 1, 2, 3, 7, 8, 31, 32, 33, 63, 64, 65, 2048, 2049, 65536} {
		data := bytes.Repeat([]byte{0xdc}, n)
		for _, x := range []any{
			&trialWB{math.SmallestNonzeroFloat64, string(data), math.MinInt64},
			&trialWM{42222, string(data), -0.45},
			&trialWE{string(data), math.Inf(1), math.MaxInt64},
			&trialBlob{data, 7, 128},
		} {
			typ := reflect.TypeOf(x).Elem()
			fs, err := defs.ResolveFields(typ)
			require.NoError(t, err)
			p := widePlan(fs)
			require.NotNil(t, p)
			wire, err := AppendObject(nil, x)
			require.NoError(t, err)
			require.Equal(t, n+30, len(wire))
			ptr := reflect.ValueOf(x).UnsafePointer()
			input := bytes.Clone(wire)
			out := reflect.New(typ)
			check := func(b []byte) {
				var slab noscanSlab
				out.Elem().SetZero()
				require.Zero(t, p.read(b, out.UnsafePointer(), &slab))
				require.True(t, out.Elem().IsZero())
				require.Zero(t, slab.pos)
			}
			for i := 0; i < len(input) && i < 76; i++ {
				check(input[:i])
			}
			check(input[:len(input)-1])
			for i := range input {
				if i >= p.header+7 && i < p.header+7+n {
					continue
				}
				a, b := p.scalarPositions(n)
				if (i >= a+3 && i < a+11) || (i >= b+3 && i < b+11) {
					continue
				}
				input[i] ^= 0xff
				check(input)
				input[i] ^= 0xff
			}
			buf := bytes.Repeat([]byte{0xab}, len(wire)+4)
			for _, size := range []int{0, 1, 29, len(wire) - 1} {
				require.Zero(t, p.write(buf[:size], ptr))
				require.Equal(t, bytes.Repeat([]byte{0xab}, len(buf)), buf)
			}
			if p.blob {
				require.Zero(t, p.write(buf, ptr))
			} else {
				require.Equal(t, len(wire), p.write(buf[:len(wire)], ptr))
				require.Equal(t, wire, buf[:len(wire)])
				require.Equal(t, bytes.Repeat([]byte{0xab}, 4), buf[len(wire):])
			}
			var slab noscanSlab
			slab.buf = make([]byte, defaultSlabSize)
			require.Equal(t, len(wire), p.read(append(input, 0xce), out.UnsafePointer(), &slab))
			for i := range input {
				input[i] = 0
			}
			runtime.GC()
			require.Equal(t, x, out.Interface())
			runtime.KeepAlive(unsafe.Pointer(ptr))
		}
	}
}
