package tests

import (
	"bytes"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"github.com/cloudwego/frugal"
	"github.com/cloudwego/frugal/internal/jit/codec"
)

type staticWriter struct {
	out   []byte
	calls int
	fail  error
}

func (w *staticWriter) WriteDirect(src []byte, remaining int) error {
	w.calls++
	if w.fail != nil {
		return w.fail
	}
	offset := len(w.out) - remaining - len(src)
	if remaining < 0 || offset < 0 {
		return fmt.Errorf("invalid direct span offset=%d remaining=%d", offset, remaining)
	}
	copy(w.out[offset:offset+len(src)], src)
	return nil
}

// Run each eligible value through the unmodified JIT path as well as the
// generated code. The hooks are enabled only in these test binaries.
func TestStaticWrites(t *testing.T) {
	sz, app := codec.TrialEncodedSize, codec.TrialAppend
	if sz == nil {
		t.Fatal("no generated size dispatch")
	}
	defer func() { codec.TrialEncodedSize, codec.TrialAppend = sz, app }()
	covered := map[string]int{}
	checks, short := 0, 0
	check := func(name string, x any, edges bool) {
		t.Helper()
		counted, active := sz(x)
		if !active {
			return
		}
		covered[name]++
		codec.TrialEncodedSize, codec.TrialAppend = nil, nil
		want := frugal.EncodedSize(x)
		if want != counted || want <= 0 {
			t.Fatalf("size %s %d %d", name, counted, want)
		}
		ref := make([]byte, want)
		n, err := frugal.EncodeObject(ref, nil, x)
		if err != nil || n != want {
			t.Fatalf("old %s n=%d expected=%d %v", name, n, want, err)
		}
		if simOrder(ref, 12, 75) != want {
			t.Fatal(name, "old wire")
		}
		codec.TrialEncodedSize, codec.TrialAppend = sz, app
		if got := frugal.EncodedSize(x); got != want {
			t.Fatal(name, "new size", got, want)
		}
		guarded := bytes.Repeat([]byte{0xa3}, want+8)
		n, err = frugal.EncodeObject(guarded[:want], nil, x)
		if err != nil || n != want || !bytes.Equal(guarded[want:], bytes.Repeat([]byte{0xa3}, 8)) {
			t.Fatal(name, "write", n, err)
		}
		simOrder(guarded[:want], 12, 75)
		if !bytes.Equal(guarded[:want], ref) {
			t.Fatal(name, "different canonical wire", want)
		}
		for _, capacity := range []int{0, want / 2, want + 17} {
			prefix := append(make([]byte, 0, 3+capacity), 1, 2, 3)
			out, err := frugal.AppendObject(prefix, x)
			if err != nil || len(out) != want+3 || !bytes.Equal(out[:3], []byte{1, 2, 3}) {
				t.Fatal(name, "append", len(out), err)
			}
			simOrder(out[3:], 12, 75)
			if !bytes.Equal(out[3:], ref) {
				t.Fatal(name, "append values")
			}
		}
		if edges && want > 1 {
			for _, limit := range []int{1, (want + 1) / 2, want - 1} {
				small := bytes.Repeat([]byte{0x64}, want+11)
				_, err = frugal.EncodeObject(small[:limit], nil, x)
				if err == nil || !bytes.Equal(small[limit:], bytes.Repeat([]byte{0x64}, len(small)-limit)) {
					t.Fatal(name, "short buffer", limit, err)
				}
				short++
			}
			codec.TrialAppend = func(b []byte, v any) ([]byte, bool) { t.Fatal("static hook used with writer"); return nil, false }
			writer := &staticWriter{out: make([]byte, want)}
			n, err = frugal.EncodeObject(writer.out, writer, x)
			if err != nil || n != want || simOrder(writer.out, 12, 75) != want || !bytes.Equal(writer.out, ref) {
				t.Fatal(name, "writer output", n, want, err)
			}
			if name == "special" && writer.calls < 2 {
				t.Fatal("missing direct payloads", writer.calls)
			}
			if writer.calls > 0 {
				writer.calls = 0
				writer.fail = fmt.Errorf("reject direct payload")
				at, fail := frugal.EncodeObject(writer.out, writer, x)
				if fail != writer.fail || writer.calls != 1 || at < 0 || at >= want {
					t.Fatal(name, "writer error", at, fail, writer.calls)
				}
			}
			codec.TrialAppend = app
		}
		checks++
	}
	factories := simFactories()
	names := make([]string, 0, len(factories))
	for k := range factories {
		names = append(names, k)
	}
	sort.Strings(names)
	rng := rand.New(rand.NewSource(172033))
	for _, name := range names {
		x := factories[name]()
		check(name, x, true)
		if _, ok := sz(x); !ok {
			continue
		}
		for i := 0; i < 24; i++ {
			x := simObject(name, simKeys("mixed", i), rng)
			check(name, x, i == 0)
			simEdit(x)
			check(name, x, i == 0)
		}
	}
	for _, n := range []int{1, 2, 3, 8, 9, 64, 257} {
		pairs := map[string]string{}
		for i := 0; i < n; i++ {
			pairs[fmt.Sprintf("%03d", i)] = string([]byte{byte(i), 0, 255})
		}
		text := "\x00序列" + strings.Repeat("v", 8193)
		score := int32(-1)
		z := &ArchListOfPtrStructs{Items: []*ArchListItem{
			nil, {ID: -1, Title: &text, Score: math.Copysign(0, -1), Tags: []string{}, Attrs: map[string]string{}},
			{Rank: &score, Score: math.Float64frombits(0x7ff8000010101000), Tags: []string{"", "foo"}, Attrs: pairs},
			{Attrs: pairs}, {Title: &text, Attrs: map[string]string{}},
		}, Total: -2}
		check("special", z, true)
		// Clear, grow, shrink without changing the map pointer.
		for k := range pairs {
			delete(pairs, k)
		}
		pairs["updated"] = text
		pairs["\x00"] = "new"
		check("special", z, true)
	}
	var nilList *ArchListOfPtrStructs
	if n, ok := sz(nilList); !ok || n != 0 {
		t.Fatal("typed nil")
	}
	if _, ok := sz(&struct{ Extra int }{5}); ok {
		t.Fatal("unexpected schema")
	}
	if covered["special"] != 14 || covered["ShortI32"] == 0 || covered["ListOfPtrStructs_64"] == 0 {
		t.Fatal(covered)
	}
	fmt.Printf("STATIC values=%d short=%d families=%d writer=%t\n", checks, short, len(covered)-1, app != nil)
}
