//go:build (amd64 || arm64) && !race

package codec

import (
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/cloudwego/frugal/internal/opts"
	"github.com/stretchr/testify/require"
)

type sizingItem struct {
	Key   int64             `frugal:"1,required,i64"`
	Title *string           `frugal:"2,optional,string"`
	Flag  *int32            `frugal:"3,optional,i32"`
	Info  map[string]string `frugal:"4,optional,map<string:string>"`
	Score float64           `frugal:"5,default,double"`
	Tags  []string          `frugal:"6,optional,list<string>"`
}
type sizingDefault struct {
	Map   map[string]string `frugal:"1,default,map<string:string>"`
	Extra string            `frugal:"2,default,string"`
	N     *int64            `frugal:"3,optional,i64"`
}
type sizingFallback struct {
	A map[string]string `frugal:"1,optional,map<string:string>"`
	B map[string]string `frugal:"2,optional,map<string:string>"`
}
type sizingBox struct {
	Items    []*sizingItem     `frugal:"1,optional,list<sizingItem>"`
	Other    []*sizingDefault  `frugal:"2,default,list<sizingDefault>"`
	Group    map[string]string `frugal:"3,optional,map<string:string>"`
	Fallback []*sizingFallback `frugal:"5,default,list<sizingFallback>"`
	Final    int64             `frugal:"7,required,i64"`
}

func TestListSizing(t *testing.T) {
	typ := reflect.TypeOf(sizingBox{})
	ir, _, err := compileEncoderIR(typ, opts.GetDefaultOptions())
	require.NoError(t, err)
	require.Len(t, ir.sizing, 2)
	b := new(sizingBox)
	buf := make([]byte, 1<<20)
	check := func() {
		t.Helper()
		// Compare against a real write with abundant space. Writing has no sizing shortcut.
		n, err := EncodeObject(buf, nil, b)
		require.NoError(t, err)
		size := EncodedSize(b)
		require.Equal(t, n, size)
		measure, err := EncodeObject(nil, nil, b)
		require.NoError(t, err)
		require.Equal(t, n, measure)
		exact, err := EncodeObject(buf[:size], nil, b)
		require.NoError(t, err)
		require.Equal(t, n, exact)
		_, err = EncodeObject(buf[:size-1], nil, b)
		require.Error(t, err)
	}
	check()
	b.Items = []*sizingItem{}
	check()
	x := "\xff"
	flag := int32(-1)
	b.Items = append(b.Items, nil, &sizingItem{Title: &x, Flag: &flag, Tags: []string{}, Info: map[string]string{}})
	b.Other = []*sizingDefault{nil, {}, {Extra: "test", Map: map[string]string{}}}
	b.Fallback = []*sizingFallback{{A: map[string]string{"a": "z"}, B: map[string]string{"vv": "q"}}}
	check()
	v := b.Items[1]
	for i := 0; i < 16; i++ {
		v.Info[strings.Repeat("k", i)] = strings.Repeat("value", i*17)
		v.Tags = append(v.Tags, "test")
		check()
	}
	v.Info[""] = strings.Repeat("t", 65536)
	b.Other[1].Map = v.Info
	b.Group = v.Info
	check()
	delete(v.Info, "")
	check()
	b.Group = nil
	b.Other[1].Map = nil
	rnd := rand.New(rand.NewSource(7391))
	for j := 0; j < 400; j++ {
		b.Items = make([]*sizingItem, rnd.Intn(90))
		for k := range b.Items {
			if rnd.Intn(11) == 0 {
				continue
			}
			it := &sizingItem{Key: rnd.Int63()}
			if rnd.Intn(2) > 0 {
				title := fmt.Sprint(it.Key)
				it.Title = &title
			}
			if rnd.Intn(3) > 0 {
				it.Flag = &flag
			}
			if rnd.Intn(4) > 0 {
				it.Tags = make([]string, rnd.Intn(8))
				for h := range it.Tags {
					it.Tags[h] = strings.Repeat("Z", rnd.Intn(64))
				}
			}
			if rnd.Intn(6) > 0 {
				it.Info = make(map[string]string)
				n := rnd.Intn(4)
				if j%2 == 0 {
					n = 2
				}
				for h := 0; h < n; h++ {
					it.Info[fmt.Sprint(h)] = strings.Repeat("a", rnd.Intn(48))
				}
			}
			b.Items[k] = it
		}
		if j%80 == 0 {
			runtime.GC()
		}
		check()
	}
}
