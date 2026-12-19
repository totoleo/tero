//go:build (arm64 || amd64) && !race && !appengine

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
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"testing"
)

type listBlob struct {
	Padding uint64
	Start   int16  `frugal:"4,required,i16"`
	Data    []byte `frugal:"19,default,binary"`
	Last    bool   `frugal:"32,default,bool"`
}
type listKey int64
type blobI32 struct {
	Rows map[int32][]*listBlob `frugal:"1,default,map<i32:list<listBlob>>"`
}
type blobI64 struct {
	Rows map[int64][]*listBlob `frugal:"1,default,map<i64:list<listBlob>>"`
}
type blobStr struct {
	Rows map[string][]*listBlob `frugal:"1,default,map<string:list<listBlob>>"`
}
type blobEnum struct {
	Rows map[listKey][]*listBlob `frugal:"1,default,map<listKey:list<listBlob>>"`
}

// One key makes every byte of a partial encoding comparable across builds.
func blobWire(keyTag byte, key []byte, row []*listBlob) []byte {
	b := []byte{13, 0, 1, keyTag, 15, 0, 0, 0, 1}
	b = append(b, key...)
	b = append(b, 12)
	b = binary.BigEndian.AppendUint32(b, uint32(len(row)))
	for _, v := range row {
		if v != nil {
			b = append(b, 6, 0, 4)
			b = binary.BigEndian.AppendUint16(b, uint16(v.Start))
			b = append(b, 11, 0, 19)
			b = binary.BigEndian.AppendUint32(b, uint32(len(v.Data)))
			b = append(b, v.Data...)
			b = append(b, 2, 0, 32)
			if v.Last {
				b = append(b, 1)
			} else {
				b = append(b, 0)
			}
		}
		b = append(b, 0)
	}
	return append(b, 0)
}

func TestMapListPayload(t *testing.T) {
	h := sha256.New()
	cases, short := 0, 0
	check := func(v any, want []byte) {
		t.Helper()
		buf := make([]byte, len(want))
		for pass := 0; pass < 2; pass++ {
			n, e := EncodeObject(buf, nil, v)
			if e != nil || n != len(want) || !bytes.Equal(buf, want) || EncodedSize(v) != n {
				t.Fatalf("%T pass %d: n=%d want=%d, error=%v", v, pass, n, len(want), e)
			}
			result, err := AppendObject([]byte{37}, v)
			if err != nil || len(result) != 1+n || result[0] != 37 || !bytes.Equal(result[1:], want) {
				t.Fatal("append", err)
			}
		}
		for k := 0; k < len(buf); k++ {
			if len(buf) > 256 && k > 96 && k < len(buf)-96 {
				continue
			}
			dst := bytes.Repeat([]byte{0x73}, len(buf)+2)
			n, e := EncodeObject(dst[:k], nil, v)
			if e == nil || !bytes.Equal(dst[k:], bytes.Repeat([]byte{0x73}, len(dst)-k)) {
				t.Fatal("short", k, e)
			}
			fmt.Fprintf(h, "%T/%d/%d/%v", v, k, n, e)
			h.Write(dst[:k])
			short++
		}
		h.Write(want)
		cases++
	}
	for _, length := range []int{-2, -1, 0, 1, 7, 8, 16, 31, 32, 63, 64, 100, 255, 4096, 8193} {
		var row []*listBlob
		switch length {
		case -2:
		case -1:
			row = []*listBlob{nil, nil}
		default:
			v := &listBlob{Start: -97, Data: bytes.Repeat([]byte{0xfe}, length), Last: true}
			row = []*listBlob{nil, v, {Start: 19, Data: []byte{0, 1, 2}}, v, nil}
		}
		check(&blobI32{Rows: map[int32][]*listBlob{-1: row}}, blobWire(8, []byte{255, 255, 255, 255}, row))
		check(&blobI64{Rows: map[int64][]*listBlob{1 << 48: row}}, blobWire(10, []byte{0, 1, 0, 0, 0, 0, 0, 0}, row))
		check(&blobStr{Rows: map[string][]*listBlob{"ab": row}}, blobWire(11, []byte{0, 0, 0, 2, 'a', 'b'}, row))
		check(&blobEnum{Rows: map[listKey][]*listBlob{7: row}}, blobWire(8, []byte{0, 0, 0, 7}, row))
	}
	fmt.Printf("PAYLOAD %d %d %x\n", cases, short, h.Sum(nil))
}

// Race different first non-nil values against the same lazy program slot.
type concurrentBlobList struct {
	Values map[int32][]*listBlob `frugal:"1,default,map<i32:list<listBlob>>"`
}

func TestMapListPayloadConcurrency(t *testing.T) {
	ready := make(chan struct{})
	results := make(chan error, 12)
	for worker := 0; worker < 12; worker++ {
		go func(id int) {
			<-ready
			for j := 0; j < 24; j++ {
				row := []*listBlob{nil, {Start: int16(j), Data: bytes.Repeat([]byte{byte(id)}, id*23+j)}}
				want := blobWire(8, []byte{0, 0, 0, 1}, row)
				in := &concurrentBlobList{Values: map[int32][]*listBlob{1: row}}
				actual := make([]byte, len(want))
				n, e := EncodeObject(actual, nil, in)
				if e != nil || n != len(want) || !bytes.Equal(actual, want) || EncodedSize(in) != n {
					results <- fmt.Errorf("worker %d, iteration %d: n=%d, error=%v", id, j, n, e)
					return
				}
			}
			results <- nil
		}(worker)
	}
	close(ready)
	for i := 0; i < 12; i++ {
		if e := <-results; e != nil {
			t.Error(e)
		}
	}
}
