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
	"errors"
	"fmt"
	"testing"

	"github.com/cloudwego/frugal"
	fdebug "github.com/cloudwego/frugal/debug"
	freflect "github.com/cloudwego/frugal/internal/reflect"
	"github.com/stretchr/testify/require"
)

type maskedLeaf struct {
	Text string `frugal:"1,default,string"`
	ID   int32  `frugal:"2,default,i32"`
}

type maskedFrame struct {
	Text   string                `frugal:"1,default,string"`
	Data   []byte                `frugal:"2,default,binary"`
	Names  []string              `frugal:"3,default,list<string>"`
	Labels map[string]string     `frugal:"4,default,map<string:string>"`
	Rows   []*maskedLeaf         `frugal:"5,default,list<maskedLeaf>"`
	Table  map[int64]*maskedLeaf `frugal:"6,default,map<i64:maskedLeaf>"`
	Blobs  [][]byte              `frugal:"7,default,list<binary>"`
}

func maskedInput(text string, data []byte) *maskedFrame {
	row := &maskedLeaf{text, -8}
	return &maskedFrame{
		Text: text, Data: data, Names: []string{"", text, "after"},
		Labels: map[string]string{text: text}, Rows: []*maskedLeaf{nil, row, nil},
		Table: map[int64]*maskedLeaf{-1: row}, Blobs: [][]byte{nil, {}, data},
	}
}

func maskedLengths() []int {
	var lengths []int
	for i := 0; i <= 33; i++ {
		lengths = append(lengths, i)
	}
	return append(lengths, 63, 64, 65, 4095, 4096, 4097)
}

func TestMaskedBytesWidths(t *testing.T) {
	for _, n := range maskedLengths() {
		data := make([]byte, n)
		for i := range data {
			data[i] = byte(37*i + 13)
		}
		x := maskedInput(string(data), data)
		want, err := freflect.Append(nil, x)
		require.NoError(t, err)
		size := frugal.EncodedSize(x)
		require.Equal(t, len(want), size)
		for _, cut := range []int{0, 3, 7, 7 + n, size / 2, size - 1, size} {
			buf := bytes.Repeat([]byte{0xbc}, size+2)
			wrote, err := frugal.EncodeObject(buf[1:1+cut:1+cut], nil, x)
			require.Equal(t, byte(0xbc), buf[0])
			require.Equal(t, bytes.Repeat([]byte{0xbc}, size+1-cut), buf[1+cut:])
			if cut < size {
				require.Error(t, err)
				require.True(t, wrote >= 0 && wrote <= cut)
			} else {
				require.NoError(t, err)
				require.Equal(t, size, wrote)
				require.Equal(t, want, buf[1:size+1], "length %d", n)
			}
		}
		got, err := frugal.AppendObject([]byte{0xad}, x)
		require.NoError(t, err)
		require.Equal(t, append([]byte{0xad}, want...), got)
		var dst maskedFrame
		used, err := frugal.DecodeObject(got[1:], &dst)
		require.NoError(t, err)
		require.Equal(t, size, used)
		for i := range got {
			got[i] = 0xff
		}
		require.Equal(t, x.Names, dst.Names)
		require.Equal(t, x.Labels, dst.Labels)
		require.Equal(t, x.Table, dst.Table)
		require.Equal(t, data, dst.Blobs[2])
	}
}

type maskedSink struct {
	buf   []byte
	calls int
	fail  error
}

func (w *maskedSink) WriteDirect(data []byte, left int) error {
	start := len(w.buf) - left - len(data)
	if start < 0 || left < 0 || len(data) < 4096 {
		return fmt.Errorf("unexpected direct range %d, %d", len(data), left)
	}
	w.calls++
	if w.fail != nil {
		return w.fail
	}
	copy(w.buf[start:], data)
	return nil
}

func TestMaskedBytesWriter(t *testing.T) {
	type record struct {
		Name  string   `frugal:"1,default,string"`
		Data  []byte   `frugal:"2,default,binary"`
		Names []string `frugal:"3,default,list<string>"`
		Blobs [][]byte `frugal:"4,default,list<binary>"`
	}
	for _, n := range []int{4095, 4096, 4097} {
		data := bytes.Repeat([]byte{0xf2}, n)
		x := &record{string(data), data, []string{"x", string(data), "end"}, [][]byte{nil, data, {1}}}
		want, err := freflect.Append(nil, x)
		require.NoError(t, err)
		size := frugal.EncodedSize(x)
		direct := n >= 4096 && fdebug.GetStats().Memory.Count > 0
		if direct {
			w := &maskedSink{buf: make([]byte, size), fail: errors.New("writer stopped")}
			_, err := frugal.EncodeObject(w.buf, w, x)
			require.ErrorIs(t, err, w.fail)
			require.Equal(t, 1, w.calls)
		}
		w := &maskedSink{buf: make([]byte, size)}
		written, err := frugal.EncodeObject(w.buf, w, x)
		require.NoError(t, err)
		require.Equal(t, size, written)
		require.Equal(t, want, w.buf)
		if direct {
			require.Equal(t, 4, w.calls)
		} else {
			require.Zero(t, w.calls)
		}
	}
}
