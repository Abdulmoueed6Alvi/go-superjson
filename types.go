package superjson

import (
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
)

// Undefined is JavaScript's undefined. A nil interface or pointer stands for null.
type Undefined struct{}

// String returns "undefined".
func (Undefined) String() string { return "undefined" }

// URL is a JavaScript URL object, kept as the exact string the sender wrote.
// *url.URL and url.URL values are also written as URLs, and a URL can be read
// into a *url.URL or url.URL field.
type URL string

// RegExp is a JavaScript regular expression: its source and flags.
type RegExp struct {
	Source string
	Flags  string
}

// String returns the regular expression as a /source/flags literal.
func (r RegExp) String() string { return "/" + r.Source + "/" + r.Flags }

// Compile compiles the expression with Go's regexp package. The i, m and s
// flags carry over; the syntax itself is not translated.
func (r RegExp) Compile() (*regexp.Regexp, error) {
	flags := ""
	for _, f := range "ims" {
		if strings.ContainsRune(r.Flags, f) {
			flags += string(f)
		}
	}
	source := r.Source
	if source == "(?:)" {
		source = ""
	}
	if flags != "" {
		source = "(?" + flags + ")" + source
	}
	return regexp.Compile(source)
}

func parseRegExp(literal string) RegExp {
	last := strings.LastIndex(literal, "/")
	if last < 1 {
		return RegExp{Source: strings.TrimPrefix(literal, "/")}
	}
	return RegExp{Source: literal[1:last], Flags: literal[last+1:]}
}

// regExpFromGo writes a Go regexp the way JavaScript's RegExp#toString would:
// slashes outside character classes are escaped.
func regExpFromGo(re *regexp.Regexp) RegExp {
	src := re.String()
	if src == "" {
		return RegExp{Source: "(?:)"}
	}
	var b strings.Builder
	escaped, inClass := false, false
	for _, ch := range src {
		switch {
		case escaped:
			escaped = false
		case ch == '\\':
			escaped = true
		case ch == '[':
			inClass = true
		case ch == ']':
			inClass = false
		case ch == '/' && !inClass:
			b.WriteByte('\\')
		}
		b.WriteRune(ch)
	}
	return RegExp{Source: b.String()}
}

// Error is a JavaScript Error read from a payload. Any Go error is written as
// an Error: its name is "Error" (or the Name of an *Error), its message is
// err.Error(), and errors.Unwrap(err) becomes its cause.
type Error struct {
	Name     string
	Message  string
	Cause    any  // the cause, when HasCause is true
	HasCause bool // whether the error had a cause property (even an undefined one)
	Stack    any  // the stack, when the sender allowed it
	Props    map[string]any
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Name
	}
	return e.Name + ": " + e.Message
}

// Unwrap returns the cause when it is an error.
func (e *Error) Unwrap() error {
	if err, ok := e.Cause.(error); ok {
		return err
	}
	return nil
}

// TypedArray is a JavaScript typed array other than Uint8Array (which is read
// as []byte). Kind is the constructor name, such as "Float32Array". Values
// holds float64 numbers, or *big.Int for BigInt64Array and BigUint64Array.
type TypedArray struct {
	Kind   string
	Values []any
}

var typedArrayKinds = map[string]bool{
	"Int8Array": true, "Uint8Array": true, "Uint8ClampedArray": true, "Int16Array": true,
	"Uint16Array": true, "Int32Array": true, "Uint32Array": true, "Float32Array": true,
	"Float64Array": true, "BigInt64Array": true, "BigUint64Array": true,
}

// Object is a JSON object that keeps its key order. Values read with
// ParseValue use it, and writing one keeps that order (with integer-like keys
// first, as JavaScript orders them).
type Object struct {
	keys   []string
	values map[string]any
}

// NewObject makes an Object from key, value pairs: NewObject("a", 1, "b", 2).
func NewObject(pairs ...any) *Object {
	o := &Object{values: map[string]any{}}
	for i := 0; i+1 < len(pairs); i += 2 {
		o.Set(fmt.Sprint(pairs[i]), pairs[i+1])
	}
	return o
}

// Get returns the value for key and whether it is there.
func (o *Object) Get(key string) (any, bool) {
	v, ok := o.values[key]
	return v, ok
}

// Set adds or replaces a key. A new key goes last.
func (o *Object) Set(key string, value any) {
	if o.values == nil {
		o.values = map[string]any{}
	}
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

// Delete removes a key.
func (o *Object) Delete(key string) {
	if _, ok := o.values[key]; !ok {
		return
	}
	delete(o.values, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// Keys returns the keys in order.
func (o *Object) Keys() []string { return append([]string(nil), o.keys...) }

// Len returns the number of keys.
func (o *Object) Len() int { return len(o.keys) }

// Map is a JavaScript Map: ordered, with keys of any type. Strings, numbers,
// booleans, nil, Undefined and bigints match by value; other keys (pointers,
// maps, slices) match by identity, as in JavaScript.
type Map struct {
	keys   []any
	values []any
	ikeys  []any
	index  map[any]int
}

// NewMap makes a Map from key, value pairs: NewMap("a", 1, 2.0, "two").
func NewMap(pairs ...any) *Map {
	m := &Map{}
	for i := 0; i+1 < len(pairs); i += 2 {
		m.Set(pairs[i], pairs[i+1])
	}
	return m
}

// Get returns the value for key and whether it is there.
func (m *Map) Get(key any) (any, bool) {
	if i, ok := m.index[sameValueZero(key)]; ok {
		return m.values[i], true
	}
	return nil, false
}

// Has reports whether key is in the map.
func (m *Map) Has(key any) bool { _, ok := m.index[sameValueZero(key)]; return ok }

// Set adds or replaces a key. A new key goes last.
func (m *Map) Set(key, value any) { m.setKeyed(key, value, sameValueZero(normalizeZero(key))) }

func (m *Map) setKeyed(key, value, k any) {
	key = normalizeZero(key)
	if m.index == nil {
		m.index = map[any]int{}
	}
	if i, ok := m.index[k]; ok {
		m.values[i] = value
		return
	}
	m.index[k] = len(m.keys)
	m.keys = append(m.keys, key)
	m.values = append(m.values, value)
	m.ikeys = append(m.ikeys, k)
}

// setDistinct adds an entry read from a payload. JavaScript objects never
// match each other there, even when equal Go values stand for them.
func (m *Map) setDistinct(key, value any) { m.setKeyed(key, value, distinctKey(normalizeZero(key))) }

// Delete removes a key.
func (m *Map) Delete(key any) {
	i, ok := m.index[sameValueZero(key)]
	if !ok {
		return
	}
	keys, values, ikeys := m.keys, m.values, m.ikeys
	m.keys, m.values, m.ikeys, m.index = nil, nil, nil, nil
	for j := range keys {
		if j != i {
			m.setKeyed(keys[j], values[j], ikeys[j])
		}
	}
}

// Len returns the number of entries.
func (m *Map) Len() int { return len(m.keys) }

// Keys returns the keys in order.
func (m *Map) Keys() []any { return append([]any(nil), m.keys...) }

// Range calls f for each entry in order until f returns false.
func (m *Map) Range(f func(key, value any) bool) {
	for i := range m.keys {
		if !f(m.keys[i], m.values[i]) {
			return
		}
	}
}

func (m *Map) nthKey(n int) (any, error) {
	if n > len(m.keys) || n < 0 {
		return nil, fmt.Errorf("superjson: index out of bounds")
	}
	if n == len(m.keys) {
		return Undefined{}, nil
	}
	return m.keys[n], nil
}

// rowValue is the value in entry row (Undefined past the end).
func (m *Map) rowValue(row int) any {
	if row < len(m.values) {
		return m.values[row]
	}
	return Undefined{}
}

func (m *Map) replaceKey(row int, newKey any) {
	keys, values, ikeys := m.keys, m.values, m.ikeys
	m.keys, m.values, m.ikeys, m.index = nil, nil, nil, nil
	for i, k := range keys {
		if i == row {
			m.setDistinct(newKey, values[i])
		} else {
			m.setKeyed(k, values[i], ikeys[i])
		}
	}
}

// Set is a JavaScript Set: ordered, matching values the way Map matches keys.
type Set struct {
	items []any
	ikeys []any
	index map[any]int
}

// NewSet makes a Set from values.
func NewSet(values ...any) *Set {
	s := &Set{}
	for _, v := range values {
		s.Add(v)
	}
	return s
}

// Add adds a value if it is not there yet.
func (s *Set) Add(value any) { s.addKeyed(value, sameValueZero(normalizeZero(value))) }

func (s *Set) addKeyed(value, k any) {
	value = normalizeZero(value)
	if s.index == nil {
		s.index = map[any]int{}
	}
	if _, ok := s.index[k]; ok {
		return
	}
	s.index[k] = len(s.items)
	s.items = append(s.items, value)
	s.ikeys = append(s.ikeys, k)
}

// addDistinct adds a value read from a payload (see Map.setDistinct).
func (s *Set) addDistinct(value any) { s.addKeyed(value, distinctKey(normalizeZero(value))) }

// Has reports whether value is in the set.
func (s *Set) Has(value any) bool { _, ok := s.index[sameValueZero(value)]; return ok }

// Delete removes a value.
func (s *Set) Delete(value any) {
	i, ok := s.index[sameValueZero(value)]
	if !ok {
		return
	}
	items, ikeys := s.items, s.ikeys
	s.items, s.ikeys, s.index = nil, nil, nil
	for j, v := range items {
		if j != i {
			s.addKeyed(v, ikeys[j])
		}
	}
}

// Len returns the number of values.
func (s *Set) Len() int { return len(s.items) }

// Values returns the values in order.
func (s *Set) Values() []any { return append([]any(nil), s.items...) }

func (s *Set) nth(n int) (any, error) {
	if n > len(s.items) || n < 0 {
		return nil, fmt.Errorf("superjson: index out of bounds")
	}
	if n == len(s.items) {
		return Undefined{}, nil
	}
	return s.items[n], nil
}

func (s *Set) replace(index int, value any) {
	items, ikeys := append([]any(nil), s.items...), append([]any(nil), s.ikeys...)
	for len(items) <= index {
		items = append(items, Undefined{})
		ikeys = append(ikeys, sameValueZero(Undefined{}))
	}
	items[index] = value
	ikeys[index] = distinctKey(normalizeZero(value))
	s.items, s.ikeys, s.index = nil, nil, nil
	for i, v := range items {
		s.addKeyed(v, ikeys[i])
	}
}

func normalizeZero(v any) any {
	if f, ok := v.(float64); ok && f == 0 {
		return 0.0
	}
	return v
}

type identityKey struct {
	t   reflect.Type
	ptr uintptr
	n   int
}

type valueKey struct {
	kind  string
	value string
}

// sameValueZero returns a comparable key that matches the way JavaScript's
// Map and Set compare keys.
func sameValueZero(v any) any {
	switch x := v.(type) {
	case nil:
		return valueKey{kind: "null"}
	case Undefined:
		return valueKey{kind: "undefined"}
	case string:
		return valueKey{"s", x}
	case URL:
		return valueKey{"url", string(x)}
	case TypedArray:
		if cap(x.Values) > 0 {
			return identityKey{t: reflect.TypeOf(x), ptr: reflect.ValueOf(x.Values).Pointer(), n: len(x.Values)}
		}
		return identityKey{t: reflect.TypeOf(x), n: -1}
	case bool:
		if x {
			return valueKey{"b", "1"}
		}
		return valueKey{"b", "0"}
	case *big.Int:
		if x == nil {
			return valueKey{kind: "null"}
		}
		return valueKey{"big", x.String()}
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) {
			return valueKey{kind: "nan"}
		}
		if f == 0 {
			f = 0
		}
		return valueKey{"n", fmt.Sprint(f)}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n := rv.Int()
		if n > maxSafeInteger || n < -maxSafeInteger {
			return valueKey{"big", fmt.Sprint(n)}
		}
		return valueKey{"n", fmt.Sprint(float64(n))}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n := rv.Uint()
		if n > maxSafeInteger {
			return valueKey{"big", fmt.Sprint(n)}
		}
		return valueKey{"n", fmt.Sprint(float64(n))}
	case reflect.String:
		return valueKey{"s", rv.String()}
	case reflect.Pointer, reflect.Map, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return identityKey{t: rv.Type(), ptr: rv.Pointer()}
	case reflect.Slice:
		return identityKey{t: rv.Type(), ptr: rv.Pointer(), n: rv.Len()}
	}
	if rv.Comparable() {
		return v
	}
	return identityKey{t: rv.Type(), ptr: 0, n: -1}
}

type uniqueKey struct{ n uint64 }

var uniqueCounter atomic.Uint64

// distinctKey is sameValueZero for JavaScript primitives and identity
// pointers; any other value gets a key of its own, the way each JavaScript
// object (Date, RegExp, URL...) is distinct.
func distinctKey(v any) any {
	switch k := sameValueZero(v).(type) {
	case valueKey:
		if k.kind != "url" {
			return k
		}
	case identityKey:
		if k.ptr != 0 {
			return k
		}
	}
	return uniqueKey{uniqueCounter.Add(1)}
}

const maxSafeInteger = 1<<53 - 1
