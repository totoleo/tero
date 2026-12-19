//go:build (amd64 || arm64) && !race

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
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
)

type ReuseOutside struct {
	Data map[string]string `frugal:"11,default,map<string:string>"`
}
type reuseUnmapped struct {
	Value int32 `frugal:"1,default,i32"`
	Cache map[string]string
	Other *ReuseOutside
	ReuseOutside
}

func TestReuseUnmappedState(t *testing.T) {
	// The decoder resets all destination fields, but a reference that
	// the schema ignores is not an offer to reuse its pointee.
	saved := map[string]string{"key": "value"}
	other := &ReuseOutside{Data: map[string]string{"other": "obj"}}
	embedded := map[string]string{"nested": "data"}
	dst := reuseUnmapped{Value: 1, Cache: saved, Other: other, ReuseOutside: ReuseOutside{Data: embedded}}
	d := NewReusableDecoder()
	n, err := d.DecodeObject([]byte{8, 0, 1, 0, 0, 0, 42, 0}, &dst)
	require.NoError(t, err)
	require.Equal(t, 8, n)
	require.Equal(t, reuseUnmapped{Value: 42}, dst)
	require.Equal(t, map[string]string{"key": "value"}, saved)
	require.Equal(t, map[string]string{"other": "obj"}, other.Data)
	require.Equal(t, map[string]string{"nested": "data"}, embedded)
}

type reuseRecursiveMeta map[string]reuseRecursiveMeta

type reuseTaggedCase struct {
	Map      map[string]string `thrift:"map,1,default"`
	Metadata reuseRecursiveMeta
}

func TestReuseTaggedContainer(t *testing.T) {
	d := NewReusableDecoder()
	before := map[string]string{"old": "discard"}
	extra := reuseRecursiveMeta{"metadata": nil}
	target := reuseTaggedCase{Map: before, Metadata: extra}
	// A recursive map hidden from the wire must not enter plan construction.
	wire := []byte{13, 0, 1, 11, 11, 0, 0, 0, 1, 0, 0, 0, 1, 'x', 0, 0, 0, 1, 'y', 0}
	n, err := d.DecodeObject(wire, &target)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.Equal(t, map[string]string{"x": "y"}, target.Map)
	require.True(t, *(*unsafe.Pointer)(unsafe.Pointer(&before)) == *(*unsafe.Pointer)(unsafe.Pointer(&target.Map)))
	require.Nil(t, target.Metadata)
	require.Equal(t, reuseRecursiveMeta{"metadata": nil}, extra)
}
