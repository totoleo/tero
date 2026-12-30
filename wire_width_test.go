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

package frugal

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"testing"
)

// The same Go type may describe an i64 in one field and an enum in another.
func TestNamedInt64WireWidth(t *testing.T) {
	type Number int64
	type Account struct {
		Balance Number `thrift:"balance,3,required"`
	}
	type Ledger struct {
		Balance Number `frugal:"1,required,i64"`
		State   Number `frugal:"2,required,Number"`
	}
	type Line struct {
		Ledger Ledger `frugal:"1,required,Ledger"`
	}
	type Batch struct {
		Amounts []Number `frugal:"1,required,list<i64>"`
	}
	type States struct {
		States []Number `frugal:"1,required,list<Number>"`
	}
	type Unique struct {
		Amounts []Number `frugal:"1,required,set<i64>"`
	}
	const large Number = 0x0102030405060708
	for _, tc := range []struct {
		name  string
		value interface{}
		wire  string
	}{
		{"thrift", &Account{large}, "0a0003010203040506070800"},
		{"mixed", &Ledger{large, -2}, "0a00010102030405060708080002fffffffe00"},
		{"nested", &Line{Ledger{large, -2}}, "0c00010a00010102030405060708080002fffffffe0000"},
		{"list", &Batch{[]Number{large, -2}}, "0f00010a000000020102030405060708fffffffffffffffe00"},
		{"enum_list", &States{[]Number{2, -2}}, "0f0001080000000200000002fffffffe00"},
		{"set", &Unique{[]Number{large, -2}}, "0e00010a000000020102030405060708fffffffffffffffe00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, err := hex.DecodeString(tc.wire)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				n := EncodedSize(tc.value)
				if n != len(want) {
					t.Fatalf("size %d, want %d", n, len(want))
				}
				buf := make([]byte, n)
				if k, err := EncodeObject(buf, nil, tc.value); err != nil || k != n || !bytes.Equal(buf, want) {
					t.Fatalf("encode = %x, %d, %v, want %x", buf, k, err, want)
				}
				got, err := AppendObject([]byte{17}, tc.value)
				if err != nil || !bytes.Equal(got, append([]byte{17}, want...)) {
					t.Fatalf("append = %x, %v", got, err)
				}
				out := reflect.New(reflect.TypeOf(tc.value).Elem()).Interface()
				if k, err := DecodeObject(buf, out); err != nil || k != n || !reflect.DeepEqual(out, tc.value) {
					t.Fatalf("decode = %#v, %d, %v, want %#v", out, k, err, tc.value)
				}
			}
		})
	}
}
