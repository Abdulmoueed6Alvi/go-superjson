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
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	typeTime        = reflect.TypeOf(time.Time{})
	typeBigInt      = reflect.TypeOf(big.Int{})
	typeURL         = reflect.TypeOf(URL(""))
	typeNetURL      = reflect.TypeOf(url.URL{})
	typeRegExp      = reflect.TypeOf(RegExp{})
	typeGoRegexp    = reflect.TypeOf(regexp.Regexp{})
	typeTypedArray  = reflect.TypeOf(TypedArray{})
	typeUndefined   = reflect.TypeOf(Undefined{})
	typeObject      = reflect.TypeOf(Object{})
	typeMap         = reflect.TypeOf(Map{})
	typeSet         = reflect.TypeOf(Set{})
	typeError       = reflect.TypeOf(Error{})
	typeRawMessage  = reflect.TypeOf(json.RawMessage(nil))
	typeErrorIface  = reflect.TypeOf((*error)(nil)).Elem()
	typeMarshaler   = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	typeEmptyStruct = reflect.TypeOf(struct{}{})
)

const isoLayout = "2006-01-02T15:04:05.000Z"

// isoString formats t as Date#toISOString does (UTC, milliseconds).
func isoString(t time.Time) string {
	t = t.UTC()
	year := t.Year()
	if year >= 0 && year <= 9999 {
		return t.Format(isoLayout)
	}
	sign := "+"
	if year < 0 {
		sign = "-"
		year = -year
	}
	return fmt.Sprintf("%s%06d%s", sign, year, t.Format("-01-02T15:04:05.000Z"))
}

type pathNode struct {
	parent *pathNode
	key    string
	hasKey bool
}

type seenNode struct {
	pathNode
	more  []*pathNode
	done  bool
	value any
	ann   any
}

type annEntry struct {
	key  string
	tree any // []any, or *pendingAnn
}

type pendingAnn struct {
	indices []annEntry
	rest    []annEntry
}

type encoder struct {
	sj     *SuperJSON
	dedupe bool
	seen   map[any]*seenNode
	order  []*seenNode
	ann    any
}

func toPath(n *pathNode) []string {
	var path []string
	for ; n != nil; n = n.parent {
		if n.hasKey {
			path = append(path, n.key)
		}
	}
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return path
}

func isArrayIndex(key string) bool {
	n := len(key)
	if n == 0 || n > 10 {
		return false
	}
	for i := 0; i < n; i++ {
		if key[i] < '0' || key[i] > '9' {
			return false
		}
	}
	if key[0] == '0' {
		return n == 1
	}
	if n < 10 {
		return true
	}
	v, _ := strconv.ParseUint(key, 10, 64)
	return v < 4294967295
}

// jsKeyOrder orders keys as Object.keys would: array indices first, ascending.
func jsKeyOrder(keys []string) []string {
	var idx, rest []string
	for _, k := range keys {
		if isArrayIndex(k) {
			idx = append(idx, k)
		} else {
			rest = append(rest, k)
		}
	}
	if len(idx) == 0 {
		return keys
	}
	sort.SliceStable(idx, func(i, j int) bool {
		a, _ := strconv.ParseUint(idx[i], 10, 64)
		b, _ := strconv.ParseUint(idx[j], 10, 64)
		return a < b
	})
	return append(idx, rest...)
}

func materialize(p *pendingAnn, prefix string, out *Object) *Object {
	for _, e := range p.indices {
		out.Set(prefix+e.key, e.tree)
	}
	for _, e := range p.rest {
		if inner, ok := e.tree.(*pendingAnn); ok {
			materialize(inner, prefix+e.key, out)
		} else {
			out.Set(prefix+e.key, e.tree)
		}
	}
	return out
}

func toRecord(a any) any {
	if p, ok := a.(*pendingAnn); ok {
		return materialize(p, "", &Object{})
	}
	return a
}

// identity returns how the walk recognizes a value it saw before, or nil for
// values it does not track (JavaScript primitives, Go values without identity).
func (e *encoder) identity(rv reflect.Value) any {
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		if rv.Type().Elem() == typeBigInt {
			return valueKey{"big", rv.Interface().(*big.Int).String()}
		}
		return identityKey{t: rv.Type(), ptr: rv.Pointer()}
	case reflect.Map:
		if rv.IsNil() {
			return nil
		}
		return identityKey{t: rv.Type(), ptr: rv.Pointer()}
	case reflect.Slice:
		if rv.IsNil() || rv.Cap() == 0 {
			return nil
		}
		return identityKey{t: rv.Type(), ptr: rv.Pointer(), n: rv.Len()}
	case reflect.Float32, reflect.Float64:
		if math.IsNaN(rv.Float()) {
			return valueKey{kind: "nan"}
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if n := rv.Int(); n > maxSafeInteger || n < -maxSafeInteger {
			return valueKey{"big", strconv.FormatInt(n, 10)}
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if n := rv.Uint(); n > maxSafeInteger {
			return valueKey{"big", strconv.FormatUint(n, 10)}
		}
	case reflect.Struct:
		if rv.Type() == typeBigInt {
			b := rv.Interface().(big.Int)
			return valueKey{"big", b.String()}
		}
	}
	return nil
}

// deref follows pointers to plain data. Pointers to types with a meaning of
// their own (*big.Int, *url.URL, *Object, errors...) are not followed.
func deref(rv reflect.Value) reflect.Value {
	for rv.Kind() == reflect.Pointer && !rv.IsNil() {
		if special(rv.Type()) {
			return rv
		}
		rv = rv.Elem()
	}
	return rv
}

func special(t reflect.Type) bool {
	if t.Kind() != reflect.Pointer {
		return false
	}
	switch t.Elem() {
	case typeObject, typeMap, typeSet, typeError, typeBigInt, typeNetURL, typeGoRegexp:
		return true
	}
	return t.Implements(typeErrorIface)
}

type kind int

const (
	kindNull kind = iota
	kindLeaf
	kindPlain
	kindDeep
)

type transformed struct {
	value any
	typ   any // string or []any{"class", name}
}

// classify decides how rv is written. For kindLeaf it returns the JSON value
// and the annotation (nil when none). For kindDeep it returns the transformed
// container. kindPlain containers are walked as they are.
func (e *encoder) classify(rv reflect.Value) (kind, *transformed, error) {
	if !rv.IsValid() {
		return kindNull, nil, nil
	}
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice:
		if rv.IsNil() {
			return kindNull, nil, nil
		}
	}
	if t, ok, err := e.sj.transformRegistered(rv); err != nil || ok {
		if err != nil {
			return 0, nil, err
		}
		return kindDeep, t, nil
	}
	if rv.Kind() == reflect.Interface {
		return e.classify(rv.Elem())
	}
	base := deref(rv)
	t := base.Type()
	switch t {
	case typeUndefined:
		return kindLeaf, &transformed{nil, "undefined"}, nil
	case typeTime:
		return kindLeaf, &transformed{isoString(base.Interface().(time.Time)), "Date"}, nil
	case typeBigInt:
		b := base.Interface().(big.Int)
		return kindLeaf, &transformed{b.String(), "bigint"}, nil
	case typeURL:
		return kindLeaf, &transformed{base.String(), "URL"}, nil
	case typeNetURL:
		u := base.Interface().(url.URL)
		return kindLeaf, &transformed{u.String(), "URL"}, nil
	case typeRegExp:
		return kindLeaf, &transformed{base.Interface().(RegExp).String(), "regexp"}, nil
	case typeTypedArray:
		ta := base.Interface().(TypedArray)
		values, err := typedArrayOut(ta.Kind, ta.Values)
		if err != nil {
			return 0, nil, err
		}
		return kindLeaf, &transformed{values, []any{"typed-array", ta.Kind}}, nil
	case typeRawMessage:
		return kindLeaf, &transformed{value: json.RawMessage(base.Bytes())}, nil
	}
	if base.Kind() == reflect.Pointer {
		switch base.Type().Elem() {
		case typeBigInt:
			return kindLeaf, &transformed{base.Interface().(*big.Int).String(), "bigint"}, nil
		case typeNetURL:
			return kindLeaf, &transformed{base.Interface().(*url.URL).String(), "URL"}, nil
		case typeGoRegexp:
			return kindLeaf, &transformed{regExpFromGo(base.Interface().(*regexp.Regexp)).String(), "regexp"}, nil
		case typeObject:
			return kindPlain, nil, nil
		case typeMap:
			m := base.Interface().(*Map)
			pairs := make([]any, 0, m.Len())
			for i := range m.keys {
				pairs = append(pairs, []any{m.keys[i], m.values[i]})
			}
			return kindDeep, &transformed{pairs, "map"}, nil
		case typeSet:
			return kindDeep, &transformed{base.Interface().(*Set).Values(), "set"}, nil
		}
	}
	if base.Type().Implements(typeErrorIface) {
		return kindDeep, &transformed{e.errorToPlain(base.Interface().(error)), "Error"}, nil
	}
	switch base.Kind() {
	case reflect.Bool, reflect.String:
		return kindLeaf, nil, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if n := base.Int(); n > maxSafeInteger || n < -maxSafeInteger {
			return kindLeaf, &transformed{strconv.FormatInt(n, 10), "bigint"}, nil
		}
		return kindLeaf, nil, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if n := base.Uint(); n > maxSafeInteger {
			return kindLeaf, &transformed{strconv.FormatUint(n, 10), "bigint"}, nil
		}
		return kindLeaf, nil, nil
	case reflect.Float32, reflect.Float64:
		if s := specialFloat(base.Float()); s != "" {
			return kindLeaf, &transformed{s, "number"}, nil
		}
		return kindLeaf, nil, nil
	case reflect.Slice, reflect.Array:
		if base.Type().Elem().Kind() == reflect.Uint8 {
			n := base.Len()
			values := make([]any, n)
			for i := 0; i < n; i++ {
				values[i] = float64(base.Index(i).Uint())
			}
			return kindLeaf, &transformed{values, []any{"typed-array", "Uint8Array"}}, nil
		}
	case reflect.Map:
		if base.Type().Elem() == typeEmptyStruct {
			keys := sortedMapKeys(base)
			values := make([]any, len(keys))
			for i, k := range keys {
				values[i] = k.Interface()
			}
			return kindDeep, &transformed{values, "set"}, nil
		}
		if base.Type().Key().Kind() != reflect.String {
			keys := sortedMapKeys(base)
			pairs := make([]any, len(keys))
			for i, k := range keys {
				pairs[i] = []any{k.Interface(), base.MapIndex(k).Interface()}
			}
			return kindDeep, &transformed{pairs, "map"}, nil
		}
	}
	if base.Type().Implements(typeMarshaler) || (base.CanAddr() && reflect.PointerTo(base.Type()).Implements(typeMarshaler)) {
		var m json.Marshaler
		if base.Type().Implements(typeMarshaler) {
			m = base.Interface().(json.Marshaler)
		} else {
			m = base.Addr().Interface().(json.Marshaler)
		}
		raw, err := m.MarshalJSON()
		if err != nil {
			return 0, nil, err
		}
		return kindLeaf, &transformed{value: json.RawMessage(raw)}, nil
	}
	switch base.Kind() {
	case reflect.Map, reflect.Slice, reflect.Array, reflect.Struct:
		return kindPlain, nil, nil
	}
	return 0, nil, &UnsupportedTypeError{Type: base.Type()}
}

// UnsupportedTypeError is returned for values superjson cannot write
// (channels, functions, complex numbers).
type UnsupportedTypeError struct{ Type reflect.Type }

func (e *UnsupportedTypeError) Error() string {
	return "superjson: unsupported type: " + e.Type.String()
}

func specialFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0 && math.Signbit(f):
		return "-0"
	}
	return ""
}

func typedArrayOut(kind string, values []any) ([]any, error) {
	if !typedArrayKinds[kind] {
		return nil, fmt.Errorf("superjson: unknown typed array kind %q", kind)
	}
	out := make([]any, len(values))
	for i, v := range values {
		if strings.HasPrefix(kind, "Big") {
			switch n := v.(type) {
			case *big.Int:
				out[i] = n.String()
			default:
				out[i] = fmt.Sprint(v)
			}
			continue
		}
		rv := reflect.ValueOf(v)
		switch rv.Kind() {
		case reflect.Float32, reflect.Float64:
			if s := specialFloat(rv.Float()); s != "" {
				out[i] = s
			} else {
				out[i] = rv.Float()
			}
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			out[i] = float64(rv.Int())
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			out[i] = float64(rv.Uint())
		default:
			return nil, fmt.Errorf("superjson: typed array value %v is not a number", v)
		}
	}
	return out, nil
}

// sortedMapKeys returns a Go map's keys in a stable order: strings and
// numbers sorted, anything else by its printed form.
func sortedMapKeys(m reflect.Value) []reflect.Value {
	keys := m.MapKeys()
	sort.SliceStable(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		switch a.Kind() {
		case reflect.String:
			return a.String() < b.String()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return a.Int() < b.Int()
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			return a.Uint() < b.Uint()
		case reflect.Float32, reflect.Float64:
			return a.Float() < b.Float()
		}
		return fmt.Sprint(a.Interface()) < fmt.Sprint(b.Interface())
	})
	return keys
}

func (e *encoder) errorToPlain(err error) *Object {
	o := &Object{}
	if je, ok := err.(*Error); ok {
		o.Set("name", je.Name)
		o.Set("message", je.Message)
		if je.HasCause {
			o.Set("cause", je.Cause)
		}
		for _, p := range e.sj.allowedErrorProps {
			if p == "stack" {
				o.Set(p, je.Stack)
			} else if v, ok := je.Props[p]; ok {
				o.Set(p, v)
			} else {
				o.Set(p, Undefined{})
			}
		}
		return o
	}
	o.Set("name", "Error")
	o.Set("message", err.Error())
	if cause := errors.Unwrap(err); cause != nil {
		o.Set("cause", cause)
	}
	for _, p := range e.sj.allowedErrorProps {
		o.Set(p, fieldByJSONName(reflect.ValueOf(err), p))
	}
	return o
}

func fieldByJSONName(rv reflect.Value, name string) any {
	rv = deref(rv)
	for rv.Kind() == reflect.Pointer && !rv.IsNil() {
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return Undefined{}
	}
	for _, f := range cachedFields(rv.Type()) {
		if f.name == name {
			if fv, ok := fieldValue(rv, f.index); ok {
				return fv.Interface()
			}
		}
	}
	return Undefined{}
}

// items lists the children of a plain container: keys (array indices as
// strings) and values, and whether it is an array.
func (e *encoder) items(rv reflect.Value) ([]string, []any, bool, error) {
	base := deref(rv)
	if base.Kind() == reflect.Interface {
		base = deref(base.Elem())
	}
	if base.Kind() == reflect.Pointer && base.Type().Elem() == typeObject {
		o := base.Interface().(*Object)
		keys := jsKeyOrder(append([]string(nil), o.keys...))
		values := make([]any, len(keys))
		for i, k := range keys {
			values[i] = o.values[k]
		}
		return keys, values, false, nil
	}
	switch base.Kind() {
	case reflect.Slice, reflect.Array:
		n := base.Len()
		keys := make([]string, n)
		values := make([]any, n)
		for i := 0; i < n; i++ {
			keys[i] = strconv.Itoa(i)
			values[i] = base.Index(i).Interface()
		}
		return keys, values, true, nil
	case reflect.Map:
		mk := sortedMapKeys(base)
		keys := make([]string, len(mk))
		byKey := map[string]any{}
		for i, k := range mk {
			keys[i] = k.String()
			byKey[keys[i]] = base.MapIndex(k).Interface()
		}
		keys = jsKeyOrder(keys)
		values := make([]any, len(keys))
		for i, k := range keys {
			values[i] = byKey[k]
		}
		return keys, values, false, nil
	case reflect.Struct:
		o := structToObject(base, nil)
		keys := jsKeyOrder(append([]string(nil), o.keys...))
		values := make([]any, len(keys))
		for i, k := range keys {
			values[i] = o.values[k]
		}
		return keys, values, false, nil
	}
	return nil, nil, false, &UnsupportedTypeError{Type: base.Type()}
}

func genericItems(v any) ([]string, []any, bool, bool) {
	switch x := v.(type) {
	case []any:
		keys := make([]string, len(x))
		for i := range x {
			keys[i] = strconv.Itoa(i)
		}
		return keys, x, true, true
	case *Object:
		keys := jsKeyOrder(append([]string(nil), x.keys...))
		values := make([]any, len(keys))
		for i, k := range keys {
			values[i] = x.values[k]
		}
		return keys, values, false, true
	}
	return nil, nil, false, false
}

var forbiddenKeys = map[string]bool{"__proto__": true, "constructor": true, "prototype": true}

func (e *encoder) walk(v any, parent *pathNode, key string, hasKey bool) (any, error) {
	rv := reflect.ValueOf(v)
	id := e.identity(rv)
	var s *seenNode
	if id != nil {
		if s = e.seen[id]; s != nil {
			s.more = append(s.more, &pathNode{parent, key, hasKey})
			if s.done {
				if e.dedupe {
					e.ann = nil
					return nil, nil
				}
				e.ann = s.ann
				return s.value, nil
			}
			e.ann = nil
			k, t, err := e.classify(rv)
			if err != nil {
				return nil, err
			}
			if k == kindPlain || k == kindDeep {
				return nil, nil
			}
			return e.finishLeaf(rv, s, t)
		}
		s = &seenNode{pathNode: pathNode{parent, key, hasKey}}
		e.seen[id] = s
		e.order = append(e.order, s)
		parent = &s.pathNode
	}

	k, t, err := e.classify(rv)
	if err != nil {
		return nil, err
	}
	if k == kindNull {
		return e.finish(s, nil, nil), nil
	}
	if k == kindLeaf {
		return e.finishLeaf(rv, s, t)
	}
	if id == nil && hasKey {
		parent = &pathNode{parent, key, true}
	}

	var keys []string
	var values []any
	var isArray bool
	if t != nil {
		var ok bool
		keys, values, isArray, ok = genericItems(t.value)
		if !ok {
			// A custom rule turned a container into a single value.
			return e.finish(s, t.value, []any{t.typ}), nil
		}
	} else {
		keys, values, isArray, err = e.items(rv)
		if err != nil {
			return nil, err
		}
	}

	var out any
	var arr []any
	var obj *Object
	if isArray {
		arr = make([]any, 0, max(len(values), 1))
	} else {
		obj = &Object{}
	}
	var inner *pendingAnn
	for i, index := range keys {
		if forbiddenKeys[index] {
			return nil, fmt.Errorf("superjson: Detected property %s. This is a prototype pollution risk, please remove it from your object", index)
		}
		walked, err := e.walk(values[i], parent, index, true)
		if err != nil {
			return nil, err
		}
		if isArray {
			arr = append(arr, walked)
		} else {
			obj.Set(index, walked)
		}
		child := e.ann
		if child != nil {
			if inner == nil {
				inner = &pendingAnn{}
			}
			escaped := escapeKey(index)
			if p, ok := child.(*pendingAnn); ok {
				inner.rest = append(inner.rest, annEntry{escaped + ".", p})
			} else if isArrayIndex(escaped) {
				inner.indices = append(inner.indices, annEntry{escaped, child})
			} else {
				inner.rest = append(inner.rest, annEntry{escaped, child})
			}
		}
	}
	if isArray {
		out = arr
	} else {
		out = obj
	}
	var ann any
	switch {
	case inner != nil && t != nil:
		ann = []any{t.typ, materialize(inner, "", &Object{})}
	case inner != nil:
		ann = inner
	case t != nil:
		ann = []any{t.typ}
	}
	return e.finish(s, out, ann), nil
}

func (e *encoder) finishLeaf(rv reflect.Value, s *seenNode, t *transformed) (any, error) {
	if t != nil {
		if t.typ == nil {
			return e.finish(s, t.value, nil), nil
		}
		return e.finish(s, t.value, []any{t.typ}), nil
	}
	return e.finish(s, plainLeaf(rv), nil), nil
}

func plainLeaf(rv reflect.Value) any {
	base := deref(rv)
	if base.Kind() == reflect.Interface {
		base = deref(base.Elem())
	}
	switch base.Kind() {
	case reflect.Bool:
		return base.Bool()
	case reflect.String:
		return base.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return base.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return base.Uint()
	case reflect.Float32:
		return float64(float32(base.Float()))
	case reflect.Float64:
		return base.Float()
	}
	return nil
}

func (e *encoder) finish(s *seenNode, value, ann any) any {
	if s != nil {
		s.done = true
		s.value = value
		s.ann = ann
	}
	e.ann = ann
	return value
}

func (e *encoder) equalities() any {
	result := &Object{}
	var root []any
	hasRoot := false
	for _, s := range e.order {
		if len(s.more) == 0 {
			continue
		}
		paths := [][]string{toPath(&s.pathNode)}
		for _, n := range s.more {
			paths = append(paths, toPath(n))
		}
		if !e.dedupe {
			sort.SliceStable(paths, func(i, j int) bool { return len(paths[i]) < len(paths[j]) })
		}
		identical := make([]any, len(paths)-1)
		for i, p := range paths[1:] {
			identical[i] = stringifyPath(p)
		}
		if len(paths[0]) == 0 {
			root, hasRoot = identical, true
		} else {
			result.Set(stringifyPath(paths[0]), identical)
		}
	}
	ordered := &Object{}
	for _, k := range jsKeyOrder(append([]string(nil), result.keys...)) {
		ordered.Set(k, result.values[k])
	}
	if hasRoot {
		if ordered.Len() == 0 {
			return []any{root}
		}
		return []any{root, ordered}
	}
	if ordered.Len() == 0 {
		return nil
	}
	return ordered
}

// ---------------------------------------------------------------- struct fields

type fieldInfo struct {
	name      string
	index     []int
	omitEmpty bool
}

var fieldCache sync.Map // reflect.Type -> []fieldInfo

func cachedFields(t reflect.Type) []fieldInfo {
	if f, ok := fieldCache.Load(t); ok {
		return f.([]fieldInfo)
	}
	fields := typeFields(t, nil, map[reflect.Type]bool{})
	fieldCache.Store(t, fields)
	return fields
}

// typeFields lists a struct's fields as encoding/json would: exported fields,
// json tag names, "-" skipped, embedded structs without a tag flattened
// (an outer field wins over an embedded one with the same name).
func typeFields(t reflect.Type, index []int, visiting map[reflect.Type]bool) []fieldInfo {
	if visiting[t] {
		return nil
	}
	visiting[t] = true
	defer delete(visiting, t)
	var out []fieldInfo
	names := map[string]bool{}
	var embedded []fieldInfo
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		idx := append(append([]int(nil), index...), i)
		if f.Anonymous && name == "" {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				embedded = append(embedded, typeFields(ft, idx, visiting)...)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		names[name] = true
		out = append(out, fieldInfo{name: name, index: idx, omitEmpty: strings.Contains(","+opts+",", ",omitempty,")})
	}
	for _, f := range embedded {
		if !names[f.name] {
			names[f.name] = true
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return lessIndex(out[i].index, out[j].index) })
	return out
}

func lessIndex(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

func fieldValue(rv reflect.Value, index []int) (reflect.Value, bool) {
	for i, x := range index {
		if i > 0 && rv.Kind() == reflect.Pointer {
			if rv.IsNil() {
				return reflect.Value{}, false
			}
			rv = rv.Elem()
		}
		rv = rv.Field(x)
	}
	return rv, true
}

func isEmptyValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	}
	return false
}

// structToObject turns a struct into an Object of its JSON fields. With
// allow set, only those fields (by JSON name) are kept, in allow's order.
func structToObject(rv reflect.Value, allow []string) *Object {
	o := &Object{}
	fields := cachedFields(rv.Type())
	if allow != nil {
		for _, name := range allow {
			o.Set(name, Undefined{})
			for _, f := range fields {
				if f.name == name {
					if fv, ok := fieldValue(rv, f.index); ok {
						o.Set(name, fv.Interface())
					}
				}
			}
		}
		return o
	}
	for _, f := range fields {
		fv, ok := fieldValue(rv, f.index)
		if !ok || (f.omitEmpty && isEmptyValue(fv)) {
			continue
		}
		o.Set(f.name, fv.Interface())
	}
	return o
}
