package superjson

import (
	"encoding/json"
	"math"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The cross-language tests run superjson itself (testdata/js, Node). Without
// Node or `npm install` there they are skipped, unless SUPERJSON_REQUIRE_JS=1.

func runJS(t *testing.T, stdin string, args ...string) []byte {
	t.Helper()
	node, err := exec.LookPath("node")
	if err == nil {
		_, err = os.Stat(filepath.Join("testdata", "js", "node_modules", "superjson"))
	}
	if err != nil {
		if os.Getenv("SUPERJSON_REQUIRE_JS") == "1" {
			t.Fatalf("node and testdata/js/node_modules are required: %v", err)
		}
		t.Skip("node or superjson not installed in testdata/js")
	}
	cmd := exec.Command(node, append([]string{"compat.mjs"}, args...)...)
	cmd.Dir = filepath.Join("testdata", "js")
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	return out
}

type jsCase struct {
	Name   string `json:"name"`
	Dedupe bool   `json:"dedupe"`
	Text   string `json:"text"`
}

func randomCount() string {
	if n := os.Getenv("SUPERJSON_RANDOM_CASES"); n != "" {
		return n
	}
	return "400"
}

func roundtrip(t *testing.T, sj *SuperJSON, text string) string {
	t.Helper()
	v, err := sj.ParseValue([]byte(text))
	if err != nil {
		t.Fatalf("parse %s: %v", text, err)
	}
	out, err := sj.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %s: %v", text, err)
	}
	return string(out)
}

func TestGoRewritesJavaScriptOutputByteForByte(t *testing.T) {
	var cases []jsCase
	if err := json.Unmarshal(runJS(t, "", "fixtures", randomCount()), &cases); err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(cases)
	var want []*string
	if err := json.Unmarshal(runJS(t, string(input), "roundtrip"), &want); err != nil {
		t.Fatal(err)
	}
	failures := 0
	for i, c := range cases {
		got := roundtrip(t, &SuperJSON{Dedupe: c.Dedupe}, c.Text)
		if want[i] == nil || got != *want[i] {
			failures++
			if failures <= 3 {
				w := "<nil>"
				if want[i] != nil {
					w = *want[i]
				}
				t.Errorf("%s\n in: %s\n js: %s\n go: %s", c.Name, c.Text, w, got)
			}
		}
	}
	if failures > 0 {
		t.Fatalf("%d of %d cases differ", failures, len(cases))
	}
}

var (
	testKeys    = []string{"a", "b", "x.y", `a\b`, "0", "7", "10", "01", "é", "π.π", "", `\.`}
	testStrings = []string{"", "hello", "a.b", "ü", "😀", "line\nbreak", `"q"`, "\u2028", "<&>"}
)

func randomValue(r *rand.Rand, depth int, pool *[]any) any {
	if len(*pool) > 0 && r.Float64() < 0.08 {
		return (*pool)[r.Intn(len(*pool))]
	}
	if depth <= 0 || r.Float64() < 0.45 {
		switch r.Intn(14) {
		case 0:
			return float64(r.Intn(2000) - 1000)
		case 1:
			return (r.Float64() - 0.5) * math.Pow(10, float64(r.Intn(40)-20))
		case 2:
			return []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.Copysign(0, -1), 0, 1<<53 - 1, 1e21, 5e-324}[r.Intn(8)]
		case 3:
			return testStrings[r.Intn(len(testStrings))]
		case 4:
			return Undefined{}
		case 5:
			return nil
		case 6:
			return r.Intn(2) == 0
		case 7:
			n := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(r.Intn(25))), nil)
			return n.Mul(n, big.NewInt(int64(r.Intn(1000000)-500000)))
		case 8:
			return time.Date(1000, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(r.Int63n(2e14)) * time.Millisecond)
		case 9:
			return []RegExp{{"a.b", "g"}, {`x\/y`, "i"}, {"(?:)", ""}}[r.Intn(3)]
		case 10:
			return []URL{"https://example.com/a%20b?x=1#f", "http://localhost:8080/"}[r.Intn(2)]
		case 11:
			switch r.Intn(4) {
			case 0:
				return TypedArray{Kind: "Float64Array", Values: []any{0.1, math.NaN(), math.Copysign(0, -1)}}
			case 1:
				return TypedArray{Kind: "Int16Array", Values: []any{1.0, -2.0, 300.0}}
			case 2:
				return []byte{0, 255, 7}
			default:
				return TypedArray{Kind: "BigInt64Array", Values: []any{big.NewInt(1), new(big.Int).Lsh(big.NewInt(-1), 63)}}
			}
		case 12:
			return testKeys[r.Intn(len(testKeys))]
		default:
			return 1.5
		}
	}
	switch r.Intn(6) {
	case 0:
		n := r.Intn(4)
		list := make([]any, n, max(n, 1))
		*pool = append(*pool, list)
		for i := range list {
			list[i] = randomValue(r, depth-1, pool)
		}
		return list
	case 1, 2:
		o := &Object{}
		*pool = append(*pool, o)
		for i := r.Intn(4); i > 0; i-- {
			o.Set(testKeys[r.Intn(len(testKeys))], randomValue(r, depth-1, pool))
		}
		return o
	case 3:
		s := &Set{}
		*pool = append(*pool, s)
		for i := r.Intn(4); i > 0; i-- {
			s.Add(randomValue(r, depth-1, pool))
		}
		return s
	case 4:
		m := &Map{}
		*pool = append(*pool, m)
		for i := r.Intn(3); i > 0; i-- {
			m.Set(randomValue(r, depth-1, pool), randomValue(r, depth-1, pool))
		}
		return m
	default:
		e := &Error{Name: []string{"Error", "TypeError"}[r.Intn(2)], Message: testStrings[r.Intn(len(testStrings))], Stack: Undefined{}}
		*pool = append(*pool, e)
		if r.Intn(2) == 0 {
			e.Cause, e.HasCause = randomValue(r, depth-1, pool), true
		}
		return e
	}
}

func TestJavaScriptReadsGoOutput(t *testing.T) {
	n, _ := strconv.Atoi(randomCount())
	var cases []jsCase
	for i := 0; i < n; i++ {
		r := rand.New(rand.NewSource(int64(i)))
		var pool []any
		sj := &SuperJSON{Dedupe: i%5 == 0}
		out, err := sj.Marshal(randomValue(r, 4, &pool))
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, jsCase{Dedupe: sj.Dedupe, Text: string(out)})
	}
	input, _ := json.Marshal(cases)
	var js []*string
	if err := json.Unmarshal(runJS(t, string(input), "roundtrip"), &js); err != nil {
		t.Fatal(err)
	}
	unchanged, failures := 0, 0
	for i, c := range cases {
		// Both sides read the payload and write it again. A few graphs do not
		// survive superjson's own round trip, so the check is that Go and
		// JavaScript agree.
		sj := &SuperJSON{Dedupe: c.Dedupe}
		v, err := sj.ParseValue([]byte(c.Text))
		if err != nil && js[i] == nil {
			continue // superjson cannot read this graph back either
		}
		var ours string
		if err == nil {
			out, merr := sj.Marshal(v)
			if merr != nil {
				t.Fatal(merr)
			}
			ours = string(out)
		}
		if js[i] == nil || *js[i] != ours {
			failures++
			if failures <= 3 {
				t.Errorf("in: %s\n go: %s\n js: %v", c.Text, ours, js[i])
			}
			continue
		}
		if *js[i] == c.Text {
			unchanged++
		}
	}
	if failures > 0 {
		t.Fatalf("%d of %d cases differ", failures, len(cases))
	}
	if unchanged < len(cases)*95/100 {
		t.Fatalf("only %d of %d payloads came back unchanged", unchanged, len(cases))
	}
}
