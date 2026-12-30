//go:build amd64 || arm64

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
	"runtime"
	"testing"

	"github.com/cloudwego/frugal/internal/jit/vm"
)

// The diagnostic native entry and the production loader must agree on
// the image format. Legacy amd64 images remain available explicitly.
func TestDecoderNativeABI(t *testing.T) {
	ir := &decIR{ins: []decInstr{{op: dDecodeMap, iv: 41}, {op: dHalt}}}
	native, err := emitDecoderNative(ir)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOARCH == "amd64" {
		expected, e := emitDecoderAMD64Mode(ir, packedDecode)
		if e != nil || !bytes.Equal(native, expected) {
			t.Fatalf("native decoder ABI mismatch: %v", e)
		}
	} else if packedDecode {
		t.Fatal("arm64 must use the context ABI")
	}
	if !packedDecode {
		ctx := vm.DecodeCtx{ResumeOff: 37, Arg0: 41}
		result := decodeWord(vm.ExitDecodeMap)
		if result.code() != vm.ExitDecodeMap || result.resume(&ctx) != 37 || result.descriptor(&ctx) != 41 {
			t.Fatal("unexpected context ABI")
		}
	}
}
