//go:build (arm64 || amd64) && !race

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
	"math/rand"
	"runtime"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
)

type overlapNode struct {
	ID       int32          `frugal:"1,required,i32"`
	Children []*overlapNode `frugal:"2,optional,list<overlapNode>"`
}

func TestReuseNestedSliceOverlap(t *testing.T) {
	// The visible ranges are disjoint, but the parent has spare capacity
	// that includes the child's slice.
	storage := []*overlapNode{{ID: 1}, {ID: 2}, nil}
	dst := overlapNode{Children: storage[:1]}
	dst.Children[0].Children = storage[1:2]
	want := overlapNode{ID: 9, Children: []*overlapNode{
		{ID: 10, Children: []*overlapNode{{ID: 11}}},
		{ID: 12},
	}}
	data, err := AppendObject(nil, &want)
	require.NoError(t, err)
	d := NewReusableDecoder()
	n, err := d.DecodeObject(data, &dst)
	require.NoError(t, err)
	require.Equal(t, len(data), n)
	require.Equal(t, want, dst)
	dst.Children[1] = nil
	require.NotNil(t, dst.Children[0].Children[0])
}

type overlapValue struct {
	ID int64 `frugal:"1,required,i64"`
}

type overlapFields struct {
	Lead  int64         `frugal:"1,required,i64"`
	Value overlapValue  `frugal:"2,default,overlapValue"`
	Other *overlapValue `frugal:"3,optional,overlapValue"`
}
type overlapValues struct {
	Rows  []overlapValue `frugal:"1,default,list<overlapValue>"`
	Other *overlapValue  `frugal:"2,optional,overlapValue"`
}

func TestReusePointerToField(t *testing.T) {
	dst := overlapFields{}
	dst.Other = &dst.Value
	want := overlapFields{Lead: 1, Value: overlapValue{ID: 2}, Other: &overlapValue{ID: 3}}
	data, err := AppendObject(nil, &want)
	require.NoError(t, err)
	d := NewReusableDecoder()
	n, err := d.DecodeObject(data, &dst)
	require.NoError(t, err)
	require.Equal(t, len(data), n)
	require.Equal(t, want, dst)
	require.NotSame(t, &dst.Value, dst.Other)
}

func TestReusePointerToSlice(t *testing.T) {
	dst := overlapValues{Rows: make([]overlapValue, 2)}
	dst.Other = &dst.Rows[1]
	want := overlapValues{Rows: []overlapValue{{ID: 1}, {ID: 2}}, Other: &overlapValue{ID: 3}}
	data, err := AppendObject(nil, &want)
	require.NoError(t, err)
	d := NewReusableDecoder()
	n, err := d.DecodeObject(data, &dst)
	require.NoError(t, err)
	require.Equal(t, len(data), n)
	require.Equal(t, want, dst)
	require.NotSame(t, &dst.Rows[1], dst.Other)
}

type overlapReverse struct {
	Other *overlapValue  `frugal:"1,optional,overlapValue"`
	Rows  []overlapValue `frugal:"2,default,list<overlapValue>"`
}

func TestReusePointerBeforeSlice(t *testing.T) {
	dst := overlapReverse{Rows: make([]overlapValue, 2)}
	dst.Other = &dst.Rows[1]
	want := overlapReverse{Rows: []overlapValue{{ID: 1}, {ID: 2}}, Other: &overlapValue{ID: 3}}
	data, err := AppendObject(nil, &want)
	require.NoError(t, err)
	d := NewReusableDecoder()
	n, err := d.DecodeObject(data, &dst)
	require.NoError(t, err)
	require.Equal(t, len(data), n)
	require.Equal(t, want, dst)
	require.NotSame(t, &dst.Rows[1], dst.Other)
}

func TestReusableRanges(t *testing.T) {
	var s reuseStash
	data := make([]byte, 128<<10)
	defer runtime.KeepAlive(data)
	rng := rand.New(rand.NewSource(39))
	type interval struct{ lo, hi int }
	for trial := 0; trial < 24; trial++ {
		s.wipe()
		var accepted []interval
		check := func(lo, n int) {
			t.Helper()
			hi := lo + n
			want := true
			for _, v := range accepted {
				if v.lo < hi && lo < v.hi {
					want = false
					break
				}
			}
			if got := s.reserve(unsafe.Pointer(&data[lo]), n, 1); got != want {
				t.Fatalf("trial %d, [%d,%d), got %v, want %v", trial, lo, hi, got, want)
			}
			if want {
				accepted = append(accepted, interval{lo, hi})
			}
		}
		check(0, 1)
		check(1, 7)
		check(8, 504)
		check(511, 2)
		check(512, 9)
		check(65536, 128)
		if trial%4 == 0 {
			check(70000, 50000)
		}
		for i := 0; i < 600; i++ {
			n := rng.Intn(2000) + 1
			check(rng.Intn(len(data)-n+1), n)
		}
	}
	p := unsafe.Pointer(&data[0])
	require.False(t, s.reserve(nil, 1, 1))
	require.False(t, s.reserve(p, -1, 1))
	require.False(t, s.reserve(p, 0, 1))
	require.False(t, s.reserve(p, 1, 0))
	require.False(t, s.reserve(p, 2, ^uintptr(0)))
	s.reset()
	require.Nil(t, s.ranges)
	require.True(t, s.reserve(p, len(data), 1))
}
