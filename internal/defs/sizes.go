/*
 * Copyright 2022 CloudWeGo Authors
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

package defs

import (
	"reflect"
)

const (
	IntSize   = 4 << (^uint(0) >> 63)
	StackSize = 1024
)

// GetSize returns the fixed wire size or -1 when it depends on the value.
// A named Go int64 can represent either an i64 or an enum, even within
// the same struct. Use the type resolved for this particular field.
func GetSize(t *Type) int {
	switch t.T {
	case T_bool, T_i8:
		return 1
	case T_i16:
		return 2
	case T_i32, T_enum:
		return 4
	case T_i64, T_double:
		return 8
	case T_struct:
		return measureStruct(t.S)
	default:
		return -1
	}
}

func measureStruct(vt reflect.Type) int {
	fvs, err := ResolveFields(vt)
	if err != nil {
		return -1
	}
	rs := 0
	for _, fv := range fvs {
		if fv.Spec == Optional && fv.Default.IsValid() {
			return -1
		}
		fs := GetSize(fv.Type)
		if fs <= 0 {
			return -1
		}
		rs += fs + 3
	}
	/* all fields have fixed size, plus the STOP field */
	return rs + 1
}
