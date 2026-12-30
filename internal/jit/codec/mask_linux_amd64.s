//go:build linux && amd64 && !android && !purego

#include "textflag.h"

// func hasMaskedBytes() bool
TEXT ·hasMaskedBytes(SB), NOSPLIT, $0-1
	MOVB $0, ret+0(FP)
	XORL AX, AX
	CPUID
	CMPL AX, $7
	JB   done
	MOVL $1, AX
	CPUID
	ANDL $0x1c000000, CX // XSAVE, OSXSAVE, AVX
	CMPL CX, $0x1c000000
	JNE  done
	XORL CX, CX
	XGETBV
	ANDL $0xe6, AX       // XMM, YMM, opmask, ZMM_Hi256, Hi16_ZMM
	CMPL AX, $0xe6
	JNE  done
	MOVL $7, AX
	XORL CX, CX
	CPUID
	ANDL $0xc0010100, BX // BMI2, AVX512F, AVX512BW, AVX512VL
	CMPL BX, $0xc0010100
	JNE  done
	MOVB $1, ret+0(FP)
done:
	RET
