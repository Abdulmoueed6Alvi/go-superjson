# go-superjson

[![Go Reference](https://pkg.go.dev/badge/github.com/Abdulmoueed6Alvi/go-superjson.svg)](https://pkg.go.dev/github.com/Abdulmoueed6Alvi/go-superjson)

Read and write [superjson](https://github.com/flightcontrol-hq/superjson)
payloads in Go.

superjson is the JavaScript library (about 22 million npm downloads a week)
that tRPC, Next.js and Blitz apps use to send what plain JSON loses: dates,
`Map`, `Set`, `bigint`, `undefined`, `NaN`, regular expressions, errors and
shared or circular references. A Go service that talks to one of those apps
gets payloads like this:

```json
{"json":{"id":"12345678901234567890","seen":"1970-01-01T00:00:00.000Z"},
 "meta":{"values":{"id":["bigint"],"seen":["Date"]},"v":1}}
```

`go-superjson` reads them into your structs and writes them from your structs,
like `encoding/json`, and its output is **byte for byte what superjson writes**.

```sh
go get github.com/Abdulmoueed6Alvi/go-superjson
```

No dependencies. Go 1.21+.

## Quick start

```go
import superjson "github.com/Abdulmoueed6Alvi/go-superjson"

type Event struct {
	Name string              `json:"name"`
	At   time.Time           `json:"at"`
	Tags map[string]struct{} `json:"tags"` // a Set
	Seen *big.Int            `json:"seen,omitempty"`
}

out, err := superjson.Marshal(Event{Name: "launch", At: time.Now(), Tags: map[string]struct{}{"go": {}}})
// {"json":{"name":"launch","at":"2026-12-20T09:00:00.000Z","tags":["go"]},
//  "meta":{"values":{"at":["Date"],"tags":["set"]},"v":1}}

var e Event
err = superjson.Unmarshal(out, &e)
```

Struct fields follow `json` tags, `omitempty`, `-` and embedded structs, as
in `encoding/json`. Types that implement `json.Marshaler` /
`json.Unmarshaler` are used as they are.

## Types

| JavaScript   | Go, writing                                         | Go, reading into `any` |
|--------------|-----------------------------------------------------|------------------------|
| `Date`       | `time.Time`                                         | `time.Time` (UTC)      |
| `bigint`     | `*big.Int`, `big.Int`, integers beyond ±(2⁵³−1)     | `*big.Int`             |
| `undefined`  | `superjson.Undefined{}`                             | `Undefined{}`          |
| `NaN`, `±Infinity`, `-0` | `float64`, `float32`                    | `float64`              |
| `Map`        | `*superjson.Map`, maps with non-string keys         | `*Map`                 |
| `Set`        | `*superjson.Set`, `map[T]struct{}`                  | `*Set`                 |
| `RegExp`     | `*regexp.Regexp`, `superjson.RegExp`                | `RegExp`               |
| `URL`        | `*url.URL`, `url.URL`, `superjson.URL`              | `URL`                  |
| `Error`      | any `error` (`errors.Unwrap` becomes `cause`)       | `*superjson.Error`     |
| typed arrays | `[]byte` (Uint8Array), `superjson.TypedArray`       | `[]byte`, `TypedArray` |
| object/array | structs, `map[string]T`, `*superjson.Object`, slices | `map[string]any`, `[]any` |

Typed targets take what fits: a Date into `time.Time`,
a bigint into `int64`, `uint64` or `*big.Int`, a Set into a slice
or `map[T]struct{}`, a Map into `map[K]V`, an Error into `error`, a URL into
`*url.URL` or `string`.

`*superjson.Map` and `*superjson.Set` keep insertion order and match keys the
way JavaScript does: strings, numbers, booleans, nil and bigints by value,
pointers, maps and slices by identity. Go maps have no order, so their keys
are written sorted.

## Shared values and cycles

A pointer, map or slice that appears more than once is written once and
linked, and `Unmarshal` links it again, so cycles survive:

```go
type Node struct {
	Name string `json:"name"`
	Next *Node  `json:"next"`
}
loop := &Node{Name: "loop"}
loop.Next = loop

out, _ := superjson.Marshal(loop)
// {"json":{"name":"loop","next":null},"meta":{"referentialEqualities":[["next"]],"v":1}}

var back *Node
superjson.Unmarshal(out, &back) // back.Next == back
```

`&superjson.SuperJSON{Dedupe: true}` writes repeated values once and `null`
elsewhere, like superjson's `dedupe` option.

## Talking to tRPC

`superjson.Payload` marshals to and from `{"json": ..., "meta": ...}` with
`encoding/json`, so it fits inside a tRPC response:

```go
var envelope struct {
	Result struct {
		Data superjson.Payload `json:"data"`
	} `json:"result"`
}
json.NewDecoder(resp.Body).Decode(&envelope)

var posts []Post
err := superjson.Deserialize(&envelope.Result.Data, &posts)
```

A query's input goes in the URL: `"?input=" + url.QueryEscape(string(out))`
with `out` from `superjson.Marshal(input)`. See `examples/trpc`.

## Classes, custom types and symbols

```go
sj := superjson.New()
sj.RegisterClass(Point{}, "Point")          // ["class", "Point"]
sj.RegisterCustom(superjson.Custom{         // ["custom", "decimal.js"]
	Name:         "decimal.js",
	IsApplicable: func(v any) bool { _, ok := v.(Decimal); return ok },
	Serialize:    func(v any) (any, error) { return v.(Decimal).String(), nil },
	Deserialize:  func(v any) (any, error) { return ParseDecimal(v.(string)) },
})
sj.AllowErrorProps("code")                  // send err.Code with errors

out, err := sj.Marshal(value)
err = sj.Unmarshal(out, &target)
```

Use the identifiers the JavaScript side registered.

## Exact round trips

`ParseValue` reads a payload into values that keep everything it says
(`*superjson.Object` keeps key order), and `Marshal` writes such a value back
to the same bytes. That is what the cross-language tests check.

## Compatibility

- Format: superjson 2.2 (`"v": 1`), and older payloads without `v`.
- Tested against superjson 2.2.7 on Node 22: thousands of random values with
  maps, sets, errors, typed arrays, odd keys and shared references are written
  by JavaScript and re-written by Go byte for byte, and the other way round.
- Like superjson, keys `__proto__`, `constructor` and `prototype` are refused.
- A few graphs (an object reached first through a link that is restored
  later) are not fully re-linked by superjson itself; go-superjson does the
  same as superjson there.

## Development

```sh
(cd testdata/js && npm install)   # superjson, for the cross-language tests
go test -race ./...
```

Without Node the cross-language tests are skipped; `SUPERJSON_REQUIRE_JS=1`
makes them required (CI sets it).

## License

MIT. go-superjson is a port of superjson by Simon Knott and contributors
(MIT). It is not affiliated with the superjson project.
