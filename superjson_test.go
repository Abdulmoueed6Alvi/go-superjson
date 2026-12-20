package superjson

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func mustMarshal(t *testing.T, sj *SuperJSON, v any) string {
	t.Helper()
	out, err := sj.Marshal(v)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return string(out)
}

func expect(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("\n got: %s\nwant: %s", got, want)
	}
}

type Post struct {
	ID        int64               `json:"id"`
	Title     string              `json:"title"`
	CreatedAt time.Time           `json:"createdAt"`
	Tags      map[string]struct{} `json:"tags"`
	Views     *big.Int            `json:"views,omitempty"`
	Draft     bool                `json:"draft,omitempty"`
	secret    string
}

func TestStructs(t *testing.T) {
	p := Post{ID: 9007199254740993, Title: "Hi", CreatedAt: time.Date(2026, 12, 20, 6, 30, 0, 123456789, time.UTC),
		Tags: map[string]struct{}{"go": {}, "trpc": {}}, secret: "x"}
	got := mustMarshal(t, New(), p)
	expect(t, got, `{"json":{"id":"9007199254740993","title":"Hi","createdAt":"2026-12-20T06:30:00.123Z","tags":["go","trpc"]},`+
		`"meta":{"values":{"id":["bigint"],"createdAt":["Date"],"tags":["set"]},"v":1}}`)
	var back Post
	if err := Unmarshal([]byte(got), &back); err != nil {
		t.Fatal(err)
	}
	if back.ID != p.ID || back.Title != "Hi" || !back.CreatedAt.Equal(p.CreatedAt.Truncate(time.Millisecond)) || len(back.Tags) != 2 {
		t.Fatalf("got %+v", back)
	}
	if _, ok := back.Tags["go"]; !ok {
		t.Fatal("missing tag")
	}
}

func TestPlainJSONHasNoMeta(t *testing.T) {
	expect(t, mustMarshal(t, New(), map[string]any{"b": 1, "a": []string{"x"}, "c": nil}), `{"json":{"a":["x"],"b":1,"c":null}}`)
	expect(t, mustMarshal(t, New(), "<&>"), `{"json":"<&>"}`)
}

func TestSpecialNumbers(t *testing.T) {
	got := mustMarshal(t, New(), []any{math.NaN(), math.Inf(1), math.Inf(-1), math.Copysign(0, -1), 0.0, 1e21, 1.0, float32(0.1)})
	expect(t, got, `{"json":["NaN","Infinity","-Infinity","-0",0,1e+21,1,0.10000000149011612],`+
		`"meta":{"values":{"0":["number"],"1":["number"],"2":["number"],"3":["number"]},"v":1}}`)
	var back []float64
	if err := Unmarshal([]byte(got), &back); err != nil {
		t.Fatal(err)
	}
	if !math.IsNaN(back[0]) || !math.IsInf(back[1], 1) || !math.Signbit(back[3]) {
		t.Fatalf("got %v", back)
	}
}

func TestFormatNumber(t *testing.T) {
	cases := map[float64]string{1: "1", 0.1: "0.1", 1e21: "1e+21", 1e20: "100000000000000000000", 1e-7: "1e-7",
		1e-6: "0.000001", -2.5: "-2.5", 5e-324: "5e-324", 123456789012345680000: "123456789012345680000"}
	for f, want := range cases {
		if got := formatNumber(f); got != want {
			t.Errorf("formatNumber(%v) = %s, want %s", f, got, want)
		}
	}
}

func TestBigIntsAndUndefined(t *testing.T) {
	n, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
	got := mustMarshal(t, New(), map[string]any{"n": n, "u": Undefined{}, "small": int64(5), "u64": uint64(1 << 63)})
	expect(t, got, `{"json":{"n":"123456789012345678901234567890","small":5,"u":null,"u64":"9223372036854775808"},`+
		`"meta":{"values":{"n":["bigint"],"u":["undefined"],"u64":["bigint"]},"v":1}}`)
	var back map[string]any
	if err := Unmarshal([]byte(got), &back); err != nil {
		t.Fatal(err)
	}
	if back["n"].(*big.Int).Cmp(n) != 0 || back["u"] != (Undefined{}) || back["small"] != 5.0 {
		t.Fatalf("got %#v", back)
	}
	var u struct {
		U64 uint64 `json:"u64"`
	}
	if err := Unmarshal([]byte(got), &u); err != nil || u.U64 != 1<<63 {
		t.Fatalf("got %v %v", u, err)
	}
}

func TestMapsAndSets(t *testing.T) {
	got := mustMarshal(t, New(), map[int]string{2: "two", 1: "one"})
	expect(t, got, `{"json":[[1,"one"],[2,"two"]],"meta":{"values":["map"],"v":1}}`)
	var back map[int]string
	if err := Unmarshal([]byte(got), &back); err != nil || back[2] != "two" {
		t.Fatalf("got %v %v", back, err)
	}
	ordered := NewMap("z", 1.0, NewObject("id", 1.0), "object key")
	got = mustMarshal(t, New(), ordered)
	expect(t, got, `{"json":[["z",1],[{"id":1},"object key"]],"meta":{"values":["map"],"v":1}}`)
	v, err := ParseValue([]byte(got))
	if err != nil {
		t.Fatal(err)
	}
	m := v.(*Map)
	if m.Len() != 2 {
		t.Fatalf("len %d", m.Len())
	}
	if val, _ := m.Get("z"); val != 1.0 {
		t.Fatalf("z = %v", val)
	}
	var asSlice []string
	if err := Unmarshal([]byte(`{"json":["b","a"],"meta":{"values":["set"],"v":1}}`), &asSlice); err != nil || !reflect.DeepEqual(asSlice, []string{"b", "a"}) {
		t.Fatalf("got %v %v", asSlice, err)
	}
}

func TestSetAndMapSemantics(t *testing.T) {
	s := NewSet(1.0, 1, "1", true, math.NaN(), math.NaN(), nil, Undefined{}, big.NewInt(1), big.NewInt(1))
	if s.Len() != 7 {
		t.Fatalf("len %d: %v", s.Len(), s.Values())
	}
	if !s.Has(math.NaN()) || !s.Has(big.NewInt(1)) || s.Has(2.0) {
		t.Fatal("Has")
	}
	s.Delete("1")
	if s.Has("1") || s.Len() != 6 {
		t.Fatal("Delete")
	}
	m := NewMap("b", 1, "a", 2)
	m.Set("b", 3)
	m.Delete("a")
	m.Set("c", 4)
	if !reflect.DeepEqual(m.Keys(), []any{"b", "c"}) {
		t.Fatalf("keys %v", m.Keys())
	}
	m.Set(math.Copysign(0, -1), "zero")
	if v, ok := m.Get(0.0); !ok || v != "zero" {
		t.Fatal("-0 key")
	}
}

type Node struct {
	Name string `json:"name"`
	Next *Node  `json:"next"`
}

func TestSharedPointersAndCycles(t *testing.T) {
	loop := &Node{Name: "loop"}
	loop.Next = loop
	other := &Node{Name: "other", Next: loop}
	got := mustMarshal(t, New(), []*Node{loop, other})
	expect(t, got, `{"json":[{"name":"loop","next":null},{"name":"other","next":{"name":"loop","next":null}}],`+
		`"meta":{"referentialEqualities":{"0":["0.next","1.next"]},"v":1}}`)
	var back []*Node
	if err := Unmarshal([]byte(got), &back); err != nil {
		t.Fatal(err)
	}
	if back[0].Next != back[0] || back[1].Next != back[0] {
		t.Fatal("pointers not shared")
	}
	var anyBack any
	if err := Unmarshal([]byte(got), &anyBack); err != nil {
		t.Fatal(err)
	}
	list := anyBack.([]any)
	first := list[0].(map[string]any)
	second := list[1].(map[string]any)
	if reflect.ValueOf(first["next"]).Pointer() != reflect.ValueOf(first).Pointer() ||
		reflect.ValueOf(second["next"]).Pointer() != reflect.ValueOf(first).Pointer() {
		t.Fatal("maps not shared")
	}
}

func TestRootCycleAndDedupe(t *testing.T) {
	r := make([]any, 1)
	r[0] = r
	expect(t, mustMarshal(t, New(), r), `{"json":[null],"meta":{"referentialEqualities":[["0"]],"v":1}}`)
	shared := NewObject("z", 1)
	expect(t, mustMarshal(t, &SuperJSON{Dedupe: true}, []any{shared, shared}),
		`{"json":[{"z":1},null],"meta":{"referentialEqualities":{"0":["1"]},"v":1}}`)
}

func TestErrors(t *testing.T) {
	err := fmt.Errorf("load config: %w", errors.New("file missing"))
	got := mustMarshal(t, New(), map[string]any{"err": err})
	expect(t, got, `{"json":{"err":{"name":"Error","message":"load config: file missing","cause":{"name":"Error","message":"file missing"}}},`+
		`"meta":{"values":{"err":["Error",{"cause":["Error"]}]},"v":1}}`)
	var back struct{ Err error }
	if err := Unmarshal([]byte(got), &back); err != nil {
		t.Fatal(err)
	}
	je, ok := back.Err.(*Error)
	if !ok || je.Message != "load config: file missing" || errors.Unwrap(je) == nil {
		t.Fatalf("got %#v", back.Err)
	}
	if je.Error() != "Error: load config: file missing" {
		t.Fatal(je.Error())
	}
}

type HTTPError struct {
	Code int `json:"code"`
}

func (e *HTTPError) Error() string { return fmt.Sprintf("status %d", e.Code) }

func TestErrorProps(t *testing.T) {
	sj := New()
	sj.AllowErrorProps("code")
	got := mustMarshal(t, sj, &HTTPError{Code: 404})
	expect(t, got, `{"json":{"name":"Error","message":"status 404","code":404},"meta":{"values":["Error"],"v":1}}`)
	v, err := sj.ParseValue([]byte(got))
	if err != nil {
		t.Fatal(err)
	}
	if v.(*Error).Props["code"] != 404.0 {
		t.Fatalf("props %v", v.(*Error).Props)
	}
	expect(t, mustMarshal(t, sj, v), got)
}

func TestRegExpsAndURLs(t *testing.T) {
	u, _ := url.Parse("https://example.com/a%20b")
	got := mustMarshal(t, New(), []any{regexp.MustCompile(`a/b`), RegExp{"x", "gi"}, u, URL("http://x.dev/")})
	expect(t, got, `{"json":["/a\\/b/","/x/gi","https://example.com/a%20b","http://x.dev/"],`+
		`"meta":{"values":{"0":["regexp"],"1":["regexp"],"2":["URL"],"3":["URL"]},"v":1}}`)
	var back struct {
		Re   *regexp.Regexp
		Re2  RegExp
		URL  *url.URL
		Text string
	}
	in := `{"json":{"re":"/^a/i","re2":"/b/g","url":"https://example.com/x","text":"http://y/"},"meta":{"values":{"re":["regexp"],"re2":["regexp"],"url":["URL"],"text":["URL"]},"v":1}}`
	if err := Unmarshal([]byte(in), &back); err != nil {
		t.Fatal(err)
	}
	if !back.Re.MatchString("ABC") || back.Re2 != (RegExp{"b", "g"}) || back.URL.Host != "example.com" || back.Text != "http://y/" {
		t.Fatalf("got %+v", back)
	}
}

func TestTypedArrays(t *testing.T) {
	got := mustMarshal(t, New(), []any{[]byte{0, 255}, TypedArray{Kind: "Float32Array", Values: []any{0.5, math.NaN()}}})
	expect(t, got, `{"json":[[0,255],[0.5,"NaN"]],"meta":{"values":{"0":[["typed-array","Uint8Array"]],"1":[["typed-array","Float32Array"]]},"v":1}}`)
	var back struct {
		Bytes  []byte
		Floats []float64
	}
	in := `{"json":{"bytes":[1,2],"floats":[1.5,"-Infinity"]},"meta":{"values":{"bytes":[["typed-array","Uint8Array"]],"floats":[["typed-array","Float64Array"]]},"v":1}}`
	if err := Unmarshal([]byte(in), &back); err != nil {
		t.Fatal(err)
	}
	if string(back.Bytes) != "\x01\x02" || back.Floats[0] != 1.5 || !math.IsInf(back.Floats[1], -1) {
		t.Fatalf("got %+v", back)
	}
}

type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

func TestRegisteredClasses(t *testing.T) {
	sj := New()
	sj.RegisterClass(Point{}, "Point")
	got := mustMarshal(t, sj, []any{Point{1, 2}, &Point{3, 4}})
	expect(t, got, `{"json":[{"x":1,"y":2},{"x":3,"y":4}],"meta":{"values":{"0":[["class","Point"]],"1":[["class","Point"]]},"v":1}}`)
	v, err := sj.ParseValue([]byte(got))
	if err != nil {
		t.Fatal(err)
	}
	if p := v.([]any)[1].(*Point); *p != (Point{3, 4}) {
		t.Fatalf("got %v", p)
	}
	var pts []Point
	if err := sj.Unmarshal([]byte(got), &pts); err != nil || pts[0] != (Point{1, 2}) {
		t.Fatalf("got %v %v", pts, err)
	}
	if _, err := New().ParseValue([]byte(got)); err == nil || !strings.Contains(err.Error(), "unknown class") {
		t.Fatalf("err %v", err)
	}
}

type Decimal struct{ Text string }

func TestCustom(t *testing.T) {
	sj := New()
	sj.RegisterCustom(Custom{
		Name:         "decimal.js",
		IsApplicable: func(v any) bool { _, ok := v.(Decimal); return ok },
		Serialize:    func(v any) (any, error) { return v.(Decimal).Text, nil },
		Deserialize:  func(v any) (any, error) { return Decimal{v.(string)}, nil },
	})
	got := mustMarshal(t, sj, map[string]any{"price": Decimal{"10.50"}})
	expect(t, got, `{"json":{"price":"10.50"},"meta":{"values":{"price":[["custom","decimal.js"]]},"v":1}}`)
	var back struct{ Price Decimal }
	if err := sj.Unmarshal([]byte(got), &back); err != nil || back.Price.Text != "10.50" {
		t.Fatalf("got %v %v", back, err)
	}
}

func TestPayloadInsideAnEnvelope(t *testing.T) {
	p, err := Serialize(map[string]any{"at": time.UnixMilli(0).UTC()})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"result": map[string]any{"data": p}})
	expect(t, string(body), `{"result":{"data":{"json":{"at":"1970-01-01T00:00:00.000Z"},"meta":{"values":{"at":["Date"]},"v":1}}}}`)
	var env struct {
		Result struct {
			Data Payload `json:"data"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatal(err)
	}
	var out struct{ At time.Time }
	if err := Deserialize(&env.Result.Data, &out); err != nil || !out.At.Equal(time.UnixMilli(0)) {
		t.Fatalf("got %v %v", out, err)
	}
}

type Base struct {
	ID string `json:"id"`
}

type Tagged struct {
	Base
	Name    string `json:"name"`
	Skip    string `json:"-"`
	Empty   string `json:"empty,omitempty"`
	Renamed int    `json:"10"`
}

func TestStructFieldRules(t *testing.T) {
	got := mustMarshal(t, New(), Tagged{Base: Base{ID: "x"}, Name: "n", Skip: "s", Renamed: 1})
	expect(t, got, `{"json":{"10":1,"id":"x","name":"n"}}`)
	var back Tagged
	if err := Unmarshal([]byte(`{"json":{"ID":"y","NAME":"m","10":2}}`), &back); err != nil {
		t.Fatal(err)
	}
	if back.ID != "y" || back.Name != "m" || back.Renamed != 2 {
		t.Fatalf("got %+v", back)
	}
}

func TestPrototypePollutionKeysAreRefused(t *testing.T) {
	if _, err := Marshal(map[string]int{"__proto__": 1}); err == nil {
		t.Fatal("expected an error")
	}
	if _, err := ParseValue([]byte(`{"json":{},"meta":{"values":{"__proto__.x":["undefined"]},"v":1}}`)); err == nil {
		t.Fatal("expected an error")
	}
}

func TestErrorsForBadInput(t *testing.T) {
	var v any
	for _, in := range []string{`{`, `[]`, `{"json":1,"meta":{"values":["nope"],"v":1}}`, `{"json":1} x`} {
		if err := Unmarshal([]byte(in), &v); err == nil {
			t.Errorf("%s: expected an error", in)
		}
	}
	if err := Unmarshal([]byte(`{"json":1}`), v); err == nil {
		t.Error("non-pointer target accepted")
	}
	var n int8
	if err := Unmarshal([]byte(`{"json":300}`), &n); err == nil {
		t.Error("overflow accepted")
	}
	if _, err := Marshal(make(chan int)); err == nil {
		t.Error("channel accepted")
	}
}

func TestStringsKeepLoneSurrogates(t *testing.T) {
	in := `{"json":["\ud800","😀","\u2028","\u0000"]}`
	v, err := ParseValue([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, mustMarshal(t, New(), v), `{"json":["\ud800","😀","`+"\u2028"+`","\u0000"]}`)
}

func TestLegacyPaths(t *testing.T) {
	v, err := ParseValue([]byte(`{"json":{"a.b":null},"meta":{"values":{"a\\.b":["undefined"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := v.(*Object).Get("a.b"); got != (Undefined{}) {
		t.Fatalf("got %v", got)
	}
}

func TestDates(t *testing.T) {
	expect(t, mustMarshal(t, New(), time.Date(999, 2, 3, 0, 0, 0, 0, time.UTC)), `{"json":"0999-02-03T00:00:00.000Z","meta":{"values":["Date"],"v":1}}`)
	expect(t, mustMarshal(t, New(), time.Date(20000, 1, 1, 0, 0, 0, 0, time.UTC)), `{"json":"+020000-01-01T00:00:00.000Z","meta":{"values":["Date"],"v":1}}`)
	v, _ := ParseValue([]byte(`{"json":"+020000-01-01T00:00:00.000Z","meta":{"values":["Date"],"v":1}}`))
	if v.(time.Time).Year() != 20000 {
		t.Fatalf("got %v", v)
	}
	v, _ = ParseValue([]byte(`{"json":"nonsense","meta":{"values":["Date"],"v":1}}`))
	if v != nil {
		t.Fatalf("got %v", v)
	}
}
