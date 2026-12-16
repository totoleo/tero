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
	"strings"
	"testing"

	"github.com/cloudwego/gopkg/protocol/thrift"
)

func TestDecodeObjectReplacesOptionalStringWithoutChangingPreviousValue(t *testing.T) {
	type message struct {
		Label *string `frugal:"1,optional,string"`
	}

	protocol := thrift.BinaryProtocol{}
	for _, test := range []struct {
		name  string
		value string
	}{
		{name: "empty", value: ""},
		{name: "short", value: "new value"},
		{name: "large", value: strings.Repeat("data", 1024)},
	} {
		t.Run(test.name, func(t *testing.T) {
			wire := protocol.AppendFieldBegin(nil, thrift.STRING, 1)
			wire = protocol.AppendString(wire, test.value)
			wire = protocol.AppendFieldStop(wire)

			const original = "previous value"
			oldValue := original
			out := message{Label: &oldValue}
			n, err := DecodeObject(wire, &out)
			if err != nil || n != len(wire) {
				t.Fatalf("DecodeObject consumed %d of %d bytes: %v", n, len(wire), err)
			}
			if out.Label == nil || *out.Label != test.value {
				t.Fatal("decoded Label does not contain the wire value")
			}
			if oldValue != original {
				t.Fatalf("DecodeObject changed the previous pointee: got %.48q, want %q", oldValue, original)
			}
		})
	}
}
