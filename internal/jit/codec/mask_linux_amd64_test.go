//go:build linux && amd64 && !android && !purego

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
	"reflect"
	"testing"

	"github.com/cloudwego/frugal/internal/opts"
	"github.com/stretchr/testify/require"
)

type maskedTestMessage struct {
	Payload []byte `frugal:"1,default,binary"`
	Tail    []byte `frugal:"2,default,binary"`
}

// A round trip alone also passes if the optimized emitter is never used.
// Match the zero-masked load and paired store in the main program.
func TestMaskedCopyHost(t *testing.T) {
	ir, _, err := compileEncoderIR(reflect.TypeOf(maskedTestMessage{}), opts.GetDefaultOptions())
	require.NoError(t, err)
	code, err := emitEncoderAMD64(ir)
	require.NoError(t, err)
	pair := []byte{0x62, 0xe1, 0x7f, 0xa9, 0x6f, 0x06, 0x62, 0xe1, 0x7f, 0x29, 0x7f, 0x07}
	require.Equal(t, hasMaskedBytes(), bytes.Contains(code, pair))
}

// The existing short-copy path snapshots both halves up to 64 bytes.
// Replacing it with a forward REP on a rightward overlap would repeat
// the first byte. Start one byte before the payload and arrange for the
// overlapping byte of the length word to already have its final value.
func TestMaskedCopyOverlap(t *testing.T) {
	for n := 1; n <= 64; n++ {
		src := make([]byte, n)
		for i := range src {
			src[i] = byte(n + 17*i)
		}
		in := &maskedTestMessage{Payload: src, Tail: []byte("done")}
		want := make([]byte, EncodedSize(in))
		size, err := EncodeObject(want, nil, in)
		require.NoError(t, err)
		require.Equal(t, len(want), size)
		b := make([]byte, len(want))
		copy(b[6:], src)
		in.Payload = b[6 : 6+n : 6+n]
		size, err = EncodeObject(b, nil, in)
		require.NoError(t, err)
		require.Equal(t, len(want), size)
		require.Equalf(t, want, b, "length %d", n)
	}
}
