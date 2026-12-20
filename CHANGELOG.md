# Changelog

## v0.1.0 (2026-12-20)

First release.

- `Marshal`, `Unmarshal`, `Serialize`, `Deserialize` and `ParseValue`, with a
  `SuperJSON` type for registered classes, custom types, symbols, extra error
  fields and the `Dedupe` option. Matches superjson 2.2.7.
- Go types map to superjson's: `time.Time` (Date), `*big.Int` and int64
  beyond 2^53 (bigint), `map[K]struct{}` and `*Set` (Set), maps with
  non-string keys and `*Map` (Map), errors (Error, with the wrapped error as
  `cause`), `*regexp.Regexp` and `RegExp`, `*url.URL` and `URL`, `[]byte`
  (Uint8Array), `TypedArray`, `Undefined`, NaN / ±Inf / -0.
- Shared pointers and maps are written once and linked; cycles work.
- Output is byte for byte what superjson writes: checked on thousands of
  random values both ways against superjson on Node.
