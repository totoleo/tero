//go:build (amd64 || arm64) && !race && !appengine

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
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type adaptiveDirectWriter struct {
	out     []byte
	lengths []int
	fail    error
}

func (w *adaptiveDirectWriter) WriteDirect(src []byte, remain int) error {
	w.lengths = append(w.lengths, len(src))
	if w.fail != nil {
		return w.fail
	}
	start := len(w.out) - remain - len(src)
	copy(w.out[start:start+len(src)], src)
	return nil
}

func TestAdaptiveMapDirectWriter(t *testing.T) {
	type child struct {
		Body []byte `frugal:"1,default,binary"`
		N    int64  `frugal:"2,required,i64"`
	}
	type msg struct {
		Children map[int32][]*child `frugal:"1,default,map<i32:list<child>>"`
		Tail     string             `frugal:"2,default,string"`
	}
	input := &msg{Children: map[int32][]*child{-17: {
		{Body: bytes.Repeat([]byte{1}, 4095), N: 23},
		{Body: bytes.Repeat([]byte{2}, 4096), N: 24},
		{Body: bytes.Repeat([]byte{3}, 8192), N: 25},
	}}, Tail: "after"}
	ref, err := AppendObject(nil, input)
	require.NoError(t, err)
	require.Equal(t, EncodedSize(input), len(ref))
	w := &adaptiveDirectWriter{out: bytes.Repeat([]byte{0xa5}, len(ref))}
	n, err := EncodeObject(w.out, w, input)
	require.NoError(t, err)
	require.Equal(t, len(ref), n)
	require.Equal(t, []int{4096, 8192}, w.lengths)
	require.Equal(t, ref, w.out)
	w.fail = errors.New("direct writer stopped")
	w.lengths = nil
	n, err = EncodeObject(w.out, w, input)
	require.ErrorIs(t, err, w.fail)
	require.Equal(t, []int{4096}, w.lengths)
	require.Equal(t, 3, n, "only the outer field header was committed")
}
