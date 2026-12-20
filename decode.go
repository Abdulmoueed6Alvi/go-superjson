package superjson

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"
	"time"
)

func (sj *SuperJSON) deserializeTree(plain, meta any) (any, error) {
	m, ok := meta.(*Object)
	if !ok {
		return plain, nil
	}
	legacy := true
	if v, ok := m.Get("v"); ok {
		if f, ok := v.(float64); ok && f >= 1 {
			legacy = false
		}
	}
	var err error
	if values, ok := m.Get("values"); ok && values != nil {
		if plain, err = sj.applyValues(plain, values, legacy); err != nil {
			return nil, err
		}
	}
	if eq, ok := m.Get("referentialEqualities"); ok && eq != nil {
		if plain, err = applyEqualities(plain, eq, legacy); err != nil {
			return nil, err
		}
	}
	return plain, nil
}

func (sj *SuperJSON) applyValues(plain, annotations any, legacy bool) (any, error) {
	var apply func(node any, path []string, tree any, pathErr error) (any, error)
	apply = func(node any, path []string, tree any, pathErr error) (any, error) {
		if tree == nil {
			return node, nil
		}
		list, isList := tree.([]any)
		var children *Object
		if isList {
			if len(list) > 1 {
				children, _ = list[1].(*Object)
			}
		} else {
			obj, ok := tree.(*Object)
			if !ok {
				return nil, fmt.Errorf("superjson: invalid annotation %v", tree)
			}
			children = obj
		}
		if children != nil {
			var parent any
			var rest []string
			if pathErr == nil {
				parent, rest, pathErr = walkDeep(node, path)
			}
			for _, key := range children.keys {
				sub, err := parsePath(key, legacy)
				if err != nil {
					return nil, err
				}
				childPath := append(append([]string(nil), rest...), sub...)
				if _, err := apply(parent, childPath, children.values[key], pathErr); err != nil {
					return nil, err
				}
			}
		}
		if !isList {
			return node, nil
		}
		if pathErr != nil {
			return nil, pathErr
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("superjson: empty annotation")
		}
		var mapErr error
		out, err := setDeep(node, path, func(v any) any {
			out, err := sj.untransform(v, list[0])
			if err != nil {
				mapErr = err
			}
			return out
		})
		if err != nil {
			return nil, err
		}
		return out, mapErr
	}
	return apply(plain, nil, annotations, nil)
}

func applyEqualities(plain, annotations any, legacy bool) (any, error) {
	apply := func(identical any, path string) error {
		p, err := parsePath(path, legacy)
		if err != nil {
			return err
		}
		target, err := getDeep(plain, p)
		if err != nil {
			return err
		}
		list, _ := identical.([]any)
		for _, other := range list {
			s, _ := other.(string)
			op, err := parsePath(s, legacy)
			if err != nil {
				return err
			}
			if plain, err = setDeep(plain, op, func(any) any { return target }); err != nil {
				return err
			}
		}
		return nil
	}
	if list, ok := annotations.([]any); ok {
		if len(list) > 0 {
			root, _ := list[0].([]any)
			for _, p := range root {
				s, _ := p.(string)
				path, err := parsePath(s, legacy)
				if err != nil {
					return nil, err
				}
				current := plain
				if plain, err = setDeep(plain, path, func(any) any { return current }); err != nil {
					return nil, err
				}
			}
		}
		if len(list) > 1 {
			if other, ok := list[1].(*Object); ok {
				for _, k := range other.keys {
					if err := apply(other.values[k], k); err != nil {
						return nil, err
					}
				}
			}
		}
		return plain, nil
	}
	obj, ok := annotations.(*Object)
	if !ok {
		return nil, fmt.Errorf("superjson: invalid referentialEqualities")
	}
	for _, k := range obj.keys {
		if err := apply(obj.values[k], k); err != nil {
			return nil, err
		}
	}
	return plain, nil
}

// ---------------------------------------------------------------- deep access

func validatePath(path []string) error {
	for _, k := range path {
		if forbiddenKeys[k] {
			return fmt.Errorf("superjson: %s is not allowed as a property", k)
		}
	}
	return nil
}

// jsIndex is +key as an array index; ok is false when it is not one.
func jsIndex(key string) (int, bool) {
	text := strings.TrimSpace(key)
	if text == "" {
		return 0, true
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || f < 0 || f != math.Trunc(f) || f > math.MaxInt32 {
		return 0, false
	}
	return int(f), true
}

func nthNumber(key string) (int, error) {
	n, ok := jsIndex(key)
	if !ok {
		return 0, errors.New("superjson: index out of bounds")
	}
	return n, nil
}

func indexGet(list []any, key string) any {
	n, ok := jsIndex(key)
	if !ok || n >= len(list) {
		return Undefined{}
	}
	return list[n]
}

func isUndefinedOrNull(v any) bool {
	if v == nil {
		return true
	}
	_, ok := v.(Undefined)
	return ok
}

func selectorIsKey(s string) bool {
	n, ok := jsIndex(s)
	return ok && n == 0
}

// attribute is obj[key] for other objects: an error's fields, a struct's fields.
func attribute(obj any, key string) any {
	if e, ok := obj.(*Error); ok {
		switch key {
		case "name":
			return e.Name
		case "message":
			return e.Message
		case "cause":
			if e.HasCause {
				return e.Cause
			}
			return Undefined{}
		case "stack":
			return e.Stack
		}
		if v, ok := e.Props[key]; ok {
			return v
		}
		return Undefined{}
	}
	return fieldByJSONName(reflect.ValueOf(obj), key)
}

func getDeep(obj any, path []string) (any, error) {
	if err := validatePath(path); err != nil {
		return nil, err
	}
	for i := 0; i < len(path); i++ {
		key := path[i]
		switch x := obj.(type) {
		case *Set:
			n, err := nthNumber(key)
			if err != nil {
				return nil, err
			}
			if obj, err = x.nth(n); err != nil {
				return nil, err
			}
		case *Map:
			row, err := nthNumber(key)
			if err != nil {
				return nil, err
			}
			i++
			selector := ""
			if i < len(path) {
				selector = path[i]
			}
			k, err := x.nthKey(row)
			if err != nil {
				return nil, err
			}
			if selectorIsKey(selector) {
				obj = k
			} else {
				obj = x.rowValue(row)
			}
		case []any:
			obj = indexGet(x, key)
		case *Object:
			if v, ok := x.Get(key); ok {
				obj = v
			} else {
				obj = Undefined{}
			}
		default:
			if isUndefinedOrNull(obj) {
				return nil, fmt.Errorf("superjson: cannot read %q of %v", key, obj)
			}
			obj = attribute(obj, key)
		}
	}
	return obj, nil
}

func walkParent(parent any, path []string) (any, int, error) {
	i := 0
	for ; i < len(path)-1; i++ {
		key := path[i]
		switch x := parent.(type) {
		case *Set:
			n, err := nthNumber(key)
			if err != nil {
				return nil, 0, err
			}
			if parent, err = x.nth(n); err != nil {
				return nil, 0, err
			}
		case *Map:
			if i == len(path)-2 {
				return parent, i, nil
			}
			row, err := nthNumber(key)
			if err != nil {
				return nil, 0, err
			}
			i++
			k, err := x.nthKey(row)
			if err != nil {
				return nil, 0, err
			}
			if selectorIsKey(path[i]) {
				parent = k
			} else {
				parent = x.rowValue(row)
			}
		case []any:
			parent = indexGet(x, key)
		case *Object:
			if v, ok := x.Get(key); ok {
				parent = v
			} else {
				parent = Undefined{}
			}
		}
	}
	return parent, i, nil
}

func walkDeep(obj any, path []string) (any, []string, error) {
	if err := validatePath(path); err != nil {
		return nil, nil, err
	}
	parent, i, err := walkParent(obj, path)
	if err != nil {
		return nil, nil, err
	}
	return parent, path[i:], nil
}

func setDeep(obj any, path []string, mapper func(any) any) (any, error) {
	if err := validatePath(path); err != nil {
		return nil, err
	}
	if len(path) == 0 {
		return mapper(obj), nil
	}
	parent, _, err := walkParent(obj, path)
	if err != nil {
		return nil, err
	}
	last := path[len(path)-1]
	switch x := parent.(type) {
	case []any:
		if n, ok := jsIndex(last); ok && n < len(x) {
			x[n] = mapper(x[n])
		}
	case *Object:
		old, ok := x.Get(last)
		if !ok {
			old = Undefined{}
		}
		x.Set(last, mapper(old))
	case *Set:
		n, err := nthNumber(last)
		if err != nil {
			return nil, err
		}
		old, err := x.nth(n)
		if err != nil {
			return nil, err
		}
		if nv := mapper(old); !sameIdentity(nv, old) {
			x.replace(n, nv)
		}
	case *Map:
		row, err := nthNumber(path[len(path)-2])
		if err != nil {
			return nil, err
		}
		k, err := x.nthKey(row)
		if err != nil {
			return nil, err
		}
		if selectorIsKey(last) {
			if nk := mapper(k); !sameIdentity(nk, k) {
				x.replaceKey(row, nk)
			}
		} else if row < len(x.values) {
			x.values[row] = mapper(x.values[row])
		} else {
			x.setDistinct(k, mapper(Undefined{}))
		}
	}
	return obj, nil
}

// sameIdentity is JavaScript's === for values read from a payload.
func sameIdentity(a, b any) bool {
	fa, aok := a.(float64)
	fb, bok := b.(float64)
	if aok && bok {
		return fa == fb
	}
	ka, kb := sameValueZero(a), sameValueZero(b)
	if vk, ok := ka.(valueKey); ok && vk.kind == "big" {
		_, aBig := a.(*big.Int)
		_, bBig := b.(*big.Int)
		if aBig && bBig {
			return a == b
		}
	}
	return ka == kb
}

// ---------------------------------------------------------------- untransform

func toNumber(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		t := strings.TrimSpace(x)
		switch t {
		case "":
			return 0
		case "Infinity", "+Infinity":
			return math.Inf(1)
		case "-Infinity":
			return math.Inf(-1)
		}
		if strings.ContainsAny(t, "iInN") && !strings.HasPrefix(strings.ToLower(t), "0x") {
			return math.NaN()
		}
		f, err := strconv.ParseFloat(t, 64)
		if err != nil {
			if n, ok := new(big.Int).SetString(t, 0); ok {
				f, _ = new(big.Float).SetInt(n).Float64()
				return f
			}
			return math.NaN()
		}
		return f
	case bool:
		if x {
			return 1
		}
		return 0
	case nil:
		return 0
	}
	return math.NaN()
}

func toBigInt(v any) (*big.Int, error) {
	switch x := v.(type) {
	case string:
		t := strings.TrimSpace(x)
		if t == "" {
			return new(big.Int), nil
		}
		if n, ok := new(big.Int).SetString(t, 0); ok {
			return n, nil
		}
		if n, ok := new(big.Int).SetString(t, 10); ok {
			return n, nil
		}
	case float64:
		if x == math.Trunc(x) && !math.IsInf(x, 0) {
			n, _ := new(big.Float).SetFloat64(x).Int(nil)
			return n, nil
		}
	case bool:
		if x {
			return big.NewInt(1), nil
		}
		return new(big.Int), nil
	}
	return nil, fmt.Errorf("superjson: cannot convert %v to a BigInt", v)
}

var dateLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04", "2006-01-02", "2006-01", "2006"}

// parseDate is new Date(value) for the strings superjson writes. Unreadable
// dates become nil.
func parseDate(v any) any {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		return time.UnixMilli(int64(x)).UTC()
	case string:
		text := strings.TrimSpace(x)
		if len(text) > 7 && (text[0] == '+' || text[0] == '-') {
			year, err := strconv.Atoi(text[1:7])
			if err != nil {
				return nil
			}
			if text[0] == '-' {
				year = -year
			}
			t, err := time.Parse("-01-02T15:04:05.999Z07:00", text[7:])
			if err != nil {
				return nil
			}
			return time.Date(year, t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
		}
		for _, layout := range dateLayouts {
			if t, err := time.Parse(layout, text); err == nil {
				return t.UTC()
			}
		}
	}
	return nil
}

func (sj *SuperJSON) untransform(v any, annotation any) (any, error) {
	if list, ok := annotation.([]any); ok {
		var kind, name string
		if len(list) > 0 {
			kind, _ = list[0].(string)
		}
		if len(list) > 1 {
			name, _ = list[1].(string)
		}
		switch kind {
		case "symbol":
			value, ok := sj.symbolByName[name]
			if !ok {
				return nil, errors.New("superjson: Trying to deserialize unknown symbol")
			}
			return value, nil
		case "class":
			entry, ok := sj.classByName[name]
			if !ok {
				return nil, fmt.Errorf("superjson: Trying to deserialize unknown class '%s'", name)
			}
			ptr := reflect.New(entry.typ)
			c := &converter{sj: sj, memo: map[memoKey]reflect.Value{}}
			if err := c.into(v, ptr.Elem()); err != nil {
				return nil, err
			}
			return ptr.Interface(), nil
		case "custom":
			for _, c := range sj.customs {
				if c.Name == name {
					return c.Deserialize(v)
				}
			}
			return nil, errors.New("superjson: Trying to deserialize unknown custom value")
		case "typed-array":
			return typedArrayIn(v, name)
		}
		return nil, fmt.Errorf("superjson: Unknown transformation: %v", annotation)
	}
	switch annotation {
	case "undefined":
		return Undefined{}, nil
	case "bigint":
		return toBigInt(v)
	case "Date":
		return parseDate(v), nil
	case "Error":
		return sj.plainToError(v), nil
	case "regexp":
		s, _ := v.(string)
		return parseRegExp(s), nil
	case "set":
		s := &Set{}
		if list, ok := v.([]any); ok {
			for _, item := range list {
				s.addDistinct(item)
			}
		}
		return s, nil
	case "map":
		m := &Map{}
		if list, ok := v.([]any); ok {
			for _, pair := range list {
				p, _ := pair.([]any)
				var k, val any = Undefined{}, Undefined{}
				if len(p) > 0 {
					k = p[0]
				}
				if len(p) > 1 {
					val = p[1]
				}
				m.setDistinct(k, val)
			}
		}
		return m, nil
	case "number":
		return toNumber(v), nil
	case "URL":
		s, _ := v.(string)
		return URL(s), nil
	}
	return nil, fmt.Errorf("superjson: Unknown transformation: %v", annotation)
}

func (sj *SuperJSON) plainToError(v any) *Error {
	e := &Error{Name: "Error", Stack: Undefined{}}
	o, ok := v.(*Object)
	if !ok {
		return e
	}
	if name, ok := o.Get("name"); ok {
		e.Name = fmt.Sprint(name)
	}
	if msg, ok := o.Get("message"); ok {
		if s, ok := msg.(string); ok {
			e.Message = s
		} else if !isUndefinedOrNull(msg) {
			e.Message = fmt.Sprint(msg)
		}
	}
	if cause, ok := o.Get("cause"); ok {
		e.Cause, e.HasCause = cause, true
	}
	if stack, ok := o.Get("stack"); ok {
		e.Stack = stack
	}
	for _, p := range sj.allowedErrorProps {
		if p == "stack" {
			continue
		}
		if e.Props == nil {
			e.Props = map[string]any{}
		}
		if val, ok := o.Get(p); ok {
			e.Props[p] = val
		} else {
			e.Props[p] = Undefined{}
		}
	}
	return e
}

func typedArrayIn(v any, kind string) (any, error) {
	if !typedArrayKinds[kind] {
		return nil, errors.New("superjson: Trying to deserialize unknown typed array")
	}
	list, _ := v.([]any)
	if kind == "Uint8Array" {
		out := make([]byte, len(list))
		for i, item := range list {
			f := toNumber(item)
			if math.IsNaN(f) || math.IsInf(f, 0) {
				f = 0
			}
			out[i] = byte(int64(f))
		}
		return out, nil
	}
	values := make([]any, len(list))
	for i, item := range list {
		if strings.HasPrefix(kind, "Big") {
			n, err := toBigInt(item)
			if err != nil {
				return nil, err
			}
			values[i] = n
		} else {
			values[i] = toNumber(item)
		}
	}
	return TypedArray{Kind: kind, Values: values}, nil
}
