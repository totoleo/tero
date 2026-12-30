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
	"bytes"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/arch/x86/x86asm"
)

type amd64TestInst struct {
	Op  string
	Len int
}

// x86asm v0.2.0 rejects EVEX and silently splits some VEX instructions
// into unrelated operations, e.g. BZHI into CMC and part of a ROL.
// These are the exact operand forms used in the JIT, assembled and
// disassembled independently with GNU as --64 and objdump -d (AT&T).
// Reject unknown operations, operands and truncated prefixes.
var amd64VectorForms = map[string]string{
	"\xc4\xe2\x70\xf5\xc0":     "BZHI",            // %ecx,%eax,%eax
	"\xc5\xfb\x92\xc8":         "KMOVD",           // %eax,%k1
	"\xc4\xe2\xf0\xf5\xc6":     "BZHI",            // %rcx,%rsi,%rax
	"\xc4\xe2\xe8\xf5\xc6":     "BZHI",            // %rdx,%rsi,%rax
	"\xc4\xe1\xfb\x92\xc8":     "KMOVQ",           // %rax,%k1
	"\xc4\xe1\xfb\x92\xd0":     "KMOVQ",           // %rax,%k2
	"\x62\xe1\x7f\xa9\x6f\x06": "VMOVDQU8",        // (%rsi),%ymm16{%k1}{z}
	"\x62\xe1\x7f\x29\x7f\x07": "VMOVDQU8",        // %ymm16,(%rdi){%k1}
	"\x62\xe1\x7f\xc9\x6f\x06": "VMOVDQU8",        // (%rsi),%zmm16{%k1}{z}
	"\x62\xe1\x7f\x49\x7f\x07": "VMOVDQU8",        // %zmm16,(%rdi){%k1}
	"\x62\xe1\x7f\xca\x6f\x0e": "VMOVDQU8",        // (%rsi),%zmm17{%k2}{z}
	"\x62\xe1\x7f\x4a\x7f\x0f": "VMOVDQU8",        // %zmm17,(%rdi){%k2}
	"\x62\xe2\x7d\x48\x5a\x08": "VBROADCASTI32X4", // (%rax),%zmm17
	"\x62\xe1\xfe\x48\x6f\x06": "VMOVDQU64",       // (%rsi),%zmm16
	"\x62\xa2\x7d\x40\x00\xc1": "VPSHUFB",         // %zmm17,%zmm16,%zmm16
	"\x62\xe2\x7e\x48\x35\x07": "VPMOVQD",         // %zmm16,(%rdi)
	"\x62\xe1\x7e\x28\x6f\x06": "VMOVDQU32",       // (%rsi),%ymm16
	"\x62\xa2\x7d\x20\x00\xc1": "VPSHUFB",         // %ymm17,%ymm16,%ymm16
	"\x62\xa2\x7d\x48\x25\xc0": "VPMOVSXDQ",       // %ymm16,%zmm16
	"\x62\xe1\xfe\x48\x7f\x07": "VMOVDQU64",       // %zmm16,(%rdi)
}

func decodeTestAMD64(src []byte) (amd64TestInst, error) {
	if len(src) > 0 {
		switch src[0] {
		case 0xc4, 0xc5, 0x62:
			for encoded, op := range amd64VectorForms {
				if bytes.HasPrefix(src, []byte(encoded)) {
					return amd64TestInst{Op: op, Len: len(encoded)}, nil
				}
			}
			return amd64TestInst{}, fmt.Errorf("unknown or truncated vector instruction at %.15x", src)
		}
	}
	inst, err := x86asm.Decode(src, 64)
	if err != nil {
		return amd64TestInst{}, err
	}
	if inst.Op == 0 || inst.Len <= 0 || inst.Len > len(src) {
		return amd64TestInst{}, fmt.Errorf("invalid instruction at %.15x", src)
	}
	return amd64TestInst{Op: inst.Op.String(), Len: inst.Len}, nil
}

func TestAMD64VectorDisassembly(t *testing.T) {
	require.Len(t, amd64VectorForms, 20)
	for encoded, op := range amd64VectorForms {
		data := []byte(encoded)
		inst, err := decodeTestAMD64(append(bytes.Clone(data), 0xc3))
		require.NoError(t, err)
		require.Equal(t, amd64TestInst{Op: op, Len: len(data)}, inst)
		for n := 0; n < len(data); n++ {
			_, err := decodeTestAMD64(data[:n])
			require.Errorf(t, err, "accepted truncated %s prefix %x", op, data[:n])
		}
		data[len(data)-1] ^= 0x80
		_, err = decodeTestAMD64(data)
		require.Errorf(t, err, "accepted unknown vector form %x", data)
	}
}
