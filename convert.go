package superjson

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// UnmarshalTypeError describes a value that does not fit the Go type it is read into.
type UnmarshalTypeError struct {
	Value string       // what the payload holds, such as "string" or "Map"
	Type  reflect.Type // the Go type it should go into
}

func (e *UnmarshalTypeError) Error() string {
	return "superjson: cannot unmarshal " + e.Value + " into Go value of type " + e.Type.String()
}

// InvalidUnmarshalError is returned when Unmarshal gets a nil or non-pointer target.
type InvalidUnmarshalError struct{ Type reflect.Type }

func (e *InvalidUnmarshalError) Error() string {
	if e.Type == nil {
		return "superjson: Unmarshal(nil)"
	}
	return "superjson: Unmarshal(non-pointer " + e.Type.String() + ")"
}

type memoKey struct {
	src any
	dst reflect.Type
}

type converter struct {
	sj   *SuperJSON
	memo map[memoKey]reflect.Value
	any  map[any]any
}

func (sj *SuperJSON) assign(value any, target any) error {
	rv := reflect.ValueOf(target)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return &InvalidUnmarshalError{reflect.TypeOf(target)}
	}
	c := &converter{sj: sj, memo: map[memoKey]reflect.Value{}, any: map[any]any{}}
	return c.into(value, rv.Elem())
}

// nodeKey identifies a container read from a payload, so a value shared in
// the payload is shared in the result.
func nodeKey(v any) any {
	switch x := v.(type) {
	case *Object, *Map, *Set, *Error:
		return x
	case []any:
		if cap(x) == 0 {
			return nil
		}
		return identityKey{t: reflect.TypeOf(x), ptr: reflect.ValueOf(x).Pointer(), n: len(x)}
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer && !rv.IsNil() {
		return identityKey{t: rv.Type(), ptr: rv.Pointer()}
	}
	return nil
}

func describe(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case Undefined:
		return "undefined"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case *Object:
		return "object"
	case []any:
		return "array"
	case *Map:
		return "Map"
	case *Set:
		return "Set"
	case time.Time:
		return "Date"
	case *big.Int:
		return "bigint"
	case *Error:
		return "Error"
	case RegExp:
		return "RegExp"
	case URL:
		return "URL"
	case TypedArray, []byte:
		return "typed array"
	}
	return fmt.Sprintf("%T", v)
}

// toAny converts a payload value to what an `any` target gets: objects become
// map[string]any, arrays []any; Maps, Sets and Errors keep their types with
// their contents converted the same way.
func (c *converter) toAny(v any) any {
	key := nodeKey(v)
	if key != nil {
		if done, ok := c.any[key]; ok {
			return done
		}
	}
	switch x := v.(type) {
	case *Object:
		out := make(map[string]any, x.Len())
		c.any[key] = out
		for _, k := range x.keys {
			out[k] = c.toAny(x.values[k])
		}
		return out
	case []any:
		out := make([]any, len(x), max(len(x), 1))
		if key != nil {
			c.any[key] = out
		}
		for i, item := range x {
			out[i] = c.toAny(item)
		}
		return out
	case *Map:
		out := &Map{}
		c.any[key] = out
		for i := range x.keys {
			out.Set(c.toAny(x.keys[i]), c.toAny(x.values[i]))
		}
		return out
	case *Set:
		out := &Set{}
		c.any[key] = out
		for _, item := range x.items {
			out.Add(c.toAny(item))
		}
		return out
	case *Error:
		out := *x
		c.any[key] = &out
		if out.HasCause {
			out.Cause = c.toAny(x.Cause)
		}
		return &out
	}
	return v
}

func (c *converter) into(src any, dst reflect.Value) error {
	dt := dst.Type()
	if dt.Kind() == reflect.Interface {
		if isUndefinedOrNull(src) {
			if _, undef := src.(Undefined); undef && dt.NumMethod() == 0 {
				dst.Set(reflect.ValueOf(src))
				return nil
			}
			dst.Set(reflect.Zero(dt))
			return nil
		}
		converted := c.toAny(src)
		cv := reflect.ValueOf(converted)
		if !cv.Type().AssignableTo(dt) {
			return &UnmarshalTypeError{describe(src), dt}
		}
		dst.Set(cv)
		return nil
	}
	if isUndefinedOrNull(src) {
		switch dt.Kind() {
		case reflect.Pointer, reflect.Map, reflect.Slice:
			dst.Set(reflect.Zero(dt))
		}
		return nil
	}

	switch dt {
	case typeTime:
		switch x := src.(type) {
		case time.Time:
			dst.Set(reflect.ValueOf(x))
			return nil
		case string, float64:
			if t, ok := parseDate(x).(time.Time); ok {
				dst.Set(reflect.ValueOf(t))
				return nil
			}
		}
		return &UnmarshalTypeError{describe(src), dt}
	case typeBigInt:
		n, err := c.bigInt(src, dt)
		if err != nil {
			return err
		}
		dst.Set(reflect.ValueOf(*n))
		return nil
	case typeNetURL:
		u, err := c.netURL(src, dt)
		if err != nil {
			return err
		}
		dst.Set(reflect.ValueOf(*u))
		return nil
	case typeURL:
		switch x := src.(type) {
		case URL:
			dst.SetString(string(x))
			return nil
		case string:
			dst.SetString(x)
			return nil
		}
		return &UnmarshalTypeError{describe(src), dt}
	case typeRegExp:
		switch x := src.(type) {
		case RegExp:
			dst.Set(reflect.ValueOf(x))
			return nil
		case string:
			dst.Set(reflect.ValueOf(parseRegExp(x)))
			return nil
		}
		return &UnmarshalTypeError{describe(src), dt}
	case typeTypedArray:
		switch x := src.(type) {
		case TypedArray:
			dst.Set(reflect.ValueOf(x))
			return nil
		case []byte:
			values := make([]any, len(x))
			for i, b := range x {
				values[i] = float64(b)
			}
			dst.Set(reflect.ValueOf(TypedArray{Kind: "Uint8Array", Values: values}))
			return nil
		}
		return &UnmarshalTypeError{describe(src), dt}
	case typeUndefined:
		return nil
	case typeRawMessage:
		raw, err := plainJSON(src)
		if err != nil {
			return err
		}
		dst.SetBytes(raw)
		return nil
	case typeErrorIface:
		if e, ok := src.(*Error); ok {
			dst.Set(reflect.ValueOf(c.toAny(e)))
			return nil
		}
		return &UnmarshalTypeError{describe(src), dt}
	}

	if dt.Kind() == reflect.Pointer {
		switch dt.Elem() {
		case typeBigInt:
			n, err := c.bigInt(src, dt)
			if err != nil {
				return err
			}
			dst.Set(reflect.ValueOf(n))
			return nil
		case typeNetURL:
			u, err := c.netURL(src, dt)
			if err != nil {
				return err
			}
			dst.Set(reflect.ValueOf(u))
			return nil
		case typeGoRegexp:
			var r RegExp
			switch x := src.(type) {
			case RegExp:
				r = x
			case string:
				r = parseRegExp(x)
			default:
				return &UnmarshalTypeError{describe(src), dt}
			}
			re, err := r.Compile()
			if err != nil {
				return err
			}
			dst.Set(reflect.ValueOf(re))
			return nil
		}
		sv := reflect.ValueOf(src)
		if sv.Type().AssignableTo(dt) {
			if dt.Elem() == typeObject || dt.Elem() == typeMap || dt.Elem() == typeSet {
				dst.Set(reflect.ValueOf(c.toAnyKeepObject(src)))
			} else {
				dst.Set(sv)
			}
			return nil
		}
		key := nodeKey(src)
		if key != nil {
			if done, ok := c.memo[memoKey{key, dt}]; ok {
				dst.Set(done)
				return nil
			}
		}
		ptr := reflect.New(dt.Elem())
		if key != nil {
			c.memo[memoKey{key, dt}] = ptr
		}
		if err := c.into(src, ptr.Elem()); err != nil {
			return err
		}
		dst.Set(ptr)
		return nil
	}

	if dst.CanAddr() {
		if u, ok := dst.Addr().Interface().(json.Unmarshaler); ok {
			raw, err := plainJSON(src)
			if err != nil {
				return err
			}
			return u.UnmarshalJSON(raw)
		}
	}

	switch dt.Kind() {
	case reflect.Bool:
		if b, ok := src.(bool); ok {
			dst.SetBool(b)
			return nil
		}
	case reflect.String:
		switch x := src.(type) {
		case string:
			dst.SetString(x)
			return nil
		case URL:
			dst.SetString(string(x))
			return nil
		case RegExp:
			dst.SetString(x.String())
			return nil
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		switch x := src.(type) {
		case float64:
			if x == math.Trunc(x) && !dst.OverflowInt(int64(x)) && x >= math.MinInt64 && x <= math.MaxInt64 {
				dst.SetInt(int64(x))
				return nil
			}
		case *big.Int:
			if x.IsInt64() && !dst.OverflowInt(x.Int64()) {
				dst.SetInt(x.Int64())
				return nil
			}
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		switch x := src.(type) {
		case float64:
			if x == math.Trunc(x) && x >= 0 && x <= math.MaxUint64 && !dst.OverflowUint(uint64(x)) {
				dst.SetUint(uint64(x))
				return nil
			}
		case *big.Int:
			if x.IsUint64() && !dst.OverflowUint(x.Uint64()) {
				dst.SetUint(x.Uint64())
				return nil
			}
		}
	case reflect.Float32, reflect.Float64:
		switch x := src.(type) {
		case float64:
			dst.SetFloat(x)
			return nil
		case *big.Int:
			f, _ := new(big.Float).SetInt(x).Float64()
			dst.SetFloat(f)
			return nil
		}
	case reflect.Struct:
		return c.intoStruct(src, dst)
	case reflect.Map:
		return c.intoMap(src, dst)
	case reflect.Slice:
		return c.intoSlice(src, dst)
	case reflect.Array:
		items, ok := c.listOf(src)
		if !ok {
			break
		}
		for i := 0; i < dst.Len(); i++ {
			if i < len(items) {
				if err := c.into(items[i], dst.Index(i)); err != nil {
					return err
				}
			} else {
				dst.Index(i).Set(reflect.Zero(dt.Elem()))
			}
		}
		return nil
	}
	return &UnmarshalTypeError{describe(src), dt}
}

// toAnyKeepObject converts the contents of an *Object, *Map or *Set for a
// target of that same type, keeping the container's type.
func (c *converter) toAnyKeepObject(v any) any {
	if o, ok := v.(*Object); ok {
		return o
	}
	return c.toAny(v)
}

func (c *converter) bigInt(src any, dt reflect.Type) (*big.Int, error) {
	switch x := src.(type) {
	case *big.Int:
		return new(big.Int).Set(x), nil
	case float64, string:
		n, err := toBigInt(x)
		if err != nil {
			return nil, &UnmarshalTypeError{describe(src), dt}
		}
		return n, nil
	}
	return nil, &UnmarshalTypeError{describe(src), dt}
}

func (c *converter) netURL(src any, dt reflect.Type) (*url.URL, error) {
	var s string
	switch x := src.(type) {
	case URL:
		s = string(x)
	case string:
		s = x
	default:
		return nil, &UnmarshalTypeError{describe(src), dt}
	}
	return url.Parse(s)
}

func (c *converter) intoStruct(src any, dst reflect.Value) error {
	dt := dst.Type()
	sv := reflect.ValueOf(src)
	if sv.Type() == dt {
		dst.Set(sv)
		return nil
	}
	if sv.Kind() == reflect.Pointer && sv.Type().Elem() == dt {
		dst.Set(sv.Elem())
		return nil
	}
	if e, ok := src.(*Error); ok && dt == typeError {
		dst.Set(reflect.ValueOf(*e))
		return nil
	}
	obj, ok := src.(*Object)
	if !ok {
		if e, isErr := src.(*Error); isErr {
			obj = NewObject("name", e.Name, "message", e.Message)
			if e.HasCause {
				obj.Set("cause", e.Cause)
			}
		} else {
			return &UnmarshalTypeError{describe(src), dt}
		}
	}
	fields := cachedFields(dt)
	for _, key := range obj.keys {
		var match *fieldInfo
		for i := range fields {
			if fields[i].name == key {
				match = &fields[i]
				break
			}
		}
		if match == nil {
			for i := range fields {
				if strings.EqualFold(fields[i].name, key) {
					match = &fields[i]
					break
				}
			}
		}
		if match == nil {
			continue
		}
		fv, err := settableField(dst, match.index)
		if err != nil {
			return err
		}
		if err := c.into(obj.values[key], fv); err != nil {
			return err
		}
	}
	return nil
}

func settableField(v reflect.Value, index []int) (reflect.Value, error) {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				if !v.CanSet() {
					return reflect.Value{}, errors.New("superjson: cannot set embedded pointer to unexported struct")
				}
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v, nil
}

func (c *converter) intoMap(src any, dst reflect.Value) error {
	dt := dst.Type()
	key := nodeKey(src)
	if key != nil {
		if done, ok := c.memo[memoKey{key, dt}]; ok {
			dst.Set(done)
			return nil
		}
	}
	out := reflect.MakeMap(dt)
	if key != nil {
		c.memo[memoKey{key, dt}] = out
	}
	setEntry := func(k, v any) error {
		kv := reflect.New(dt.Key()).Elem()
		if s, ok := k.(string); ok && dt.Key().Kind() != reflect.String && dt.Key().Kind() != reflect.Interface {
			if err := stringKeyInto(s, kv); err != nil {
				return err
			}
		} else if err := c.into(k, kv); err != nil {
			return err
		}
		vv := reflect.New(dt.Elem()).Elem()
		if err := c.into(v, vv); err != nil {
			return err
		}
		out.SetMapIndex(kv, vv)
		return nil
	}
	switch x := src.(type) {
	case *Object:
		for _, k := range x.keys {
			if err := setEntry(k, x.values[k]); err != nil {
				return err
			}
		}
	case *Map:
		for i := range x.keys {
			if err := setEntry(x.keys[i], x.values[i]); err != nil {
				return err
			}
		}
	case *Set:
		for _, item := range x.items {
			kv := reflect.New(dt.Key()).Elem()
			if err := c.into(item, kv); err != nil {
				return err
			}
			vv := reflect.New(dt.Elem()).Elem()
			if dt.Elem() != typeEmptyStruct {
				if err := c.into(true, vv); err != nil {
					return err
				}
			}
			out.SetMapIndex(kv, vv)
		}
	default:
		return &UnmarshalTypeError{describe(src), dt}
	}
	dst.Set(out)
	return nil
}

func stringKeyInto(s string, kv reflect.Value) error {
	switch kv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || kv.OverflowInt(n) {
			return &UnmarshalTypeError{"object key " + strconv.Quote(s), kv.Type()}
		}
		kv.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil || kv.OverflowUint(n) {
			return &UnmarshalTypeError{"object key " + strconv.Quote(s), kv.Type()}
		}
		kv.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return &UnmarshalTypeError{"object key " + strconv.Quote(s), kv.Type()}
		}
		kv.SetFloat(f)
	default:
		return &UnmarshalTypeError{"object key " + strconv.Quote(s), kv.Type()}
	}
	return nil
}

func (c *converter) listOf(src any) ([]any, bool) {
	switch x := src.(type) {
	case []any:
		return x, true
	case *Set:
		return x.items, true
	case TypedArray:
		return x.Values, true
	case []byte:
		out := make([]any, len(x))
		for i, b := range x {
			out[i] = float64(b)
		}
		return out, true
	}
	return nil, false
}

func (c *converter) intoSlice(src any, dst reflect.Value) error {
	dt := dst.Type()
	if dt.Elem().Kind() == reflect.Uint8 {
		switch x := src.(type) {
		case []byte:
			dst.SetBytes(append([]byte(nil), x...))
			return nil
		case string:
			b, err := base64.StdEncoding.DecodeString(x)
			if err != nil {
				return &UnmarshalTypeError{"string", dt}
			}
			dst.SetBytes(b)
			return nil
		}
	}
	items, ok := c.listOf(src)
	if !ok {
		return &UnmarshalTypeError{describe(src), dt}
	}
	key := nodeKey(src)
	if key != nil {
		if done, ok := c.memo[memoKey{key, dt}]; ok {
			dst.Set(done)
			return nil
		}
	}
	out := reflect.MakeSlice(dt, len(items), max(len(items), 1))
	if key != nil {
		c.memo[memoKey{key, dt}] = out
	}
	for i, item := range items {
		if err := c.into(item, out.Index(i)); err != nil {
			return err
		}
	}
	dst.Set(out)
	return nil
}
