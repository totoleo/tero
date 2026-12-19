// Ensure the optional lookahead is bounded even when input is malformed.
package codec

import (
	"reflect"
	"testing"
)

func TestReuseHeaderHint(t *testing.T) {
	type nested struct {
		Data [][][]map[string]string `frugal:"1,default,list<list<list<map<string:string>>>>"`
	}
	cases := []struct {
		src    any
		header []byte
		count  uint16
	}{
		{rowReuseMaps{}, []byte{13, 0, 1, 8, 15, 0, 0, 0, 16}, 16},
		{leafI32Group{}, []byte{13, 0, 1, 8, 15, 0, 0, 0, 2}, 2},
		{nested{}, []byte{15, 0, 1, 15, 0, 0, 0, 1, 15, 0, 0, 0, 8}, 8},
	}
	for _, tc := range cases {
		reusePlanMu.Lock()
		p := buildReusePlanLocked(reflect.TypeOf(tc.src))
		reusePlanMu.Unlock()
		for i := 0; i < len(tc.header); i++ {
			if n := previewRows(p, tc.header[:i]); n != 0 {
				t.Fatal(i, n)
			}
		}
		if n := previewRows(p, tc.header); n != tc.count {
			t.Fatal("count", n, tc.count)
		}
		for j := range tc.header {
			old := tc.header[j]
			for b := 0; b < 256; b++ {
				tc.header[j] = byte(b)
				if previewRows(p, tc.header) > maxStashSlices {
					t.Fatal("unbounded")
				}
			}
			tc.header[j] = old
		}
	}
}
