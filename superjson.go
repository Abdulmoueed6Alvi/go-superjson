// Package superjson reads and writes superjson payloads
// (https://github.com/flightcontrol-hq/superjson), the JSON format tRPC,
// Next.js and Blitz apps use to send dates, maps, sets, bigints, undefined,
// NaN, regular expressions, errors and shared or circular references.
//
// Marshal and Unmarshal work like encoding/json: struct fields follow json
// tags, time.Time becomes a Date, *big.Int (and int64 values beyond 2^53) a
// bigint, map[K]struct{} a Set, maps with non-string keys a Map, errors an
// Error, and pointers that appear twice are written once and linked, so cycles
// work. The output is byte for byte what superjson's stringify writes.
package superjson

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// SuperJSON holds registered classes, custom types and symbols. The package
// functions use Default.
type SuperJSON struct {
	// Dedupe writes a value that appears several times once, with null in
	// its other places (superjson's dedupe option).
	Dedupe bool

	classes           map[reflect.Type]*classEntry
	classByName       map[string]*classEntry
	customs           []*Custom
	symbols           map[any]string
	symbolByName      map[string]any
	allowedErrorProps []string
}

type classEntry struct {
	name  string
	typ   reflect.Type // the struct type
	allow []string
}

// Custom is a custom type registered with RegisterCustom.
type Custom struct {
	Name         string
	IsApplicable func(v any) bool
	Serialize    func(v any) (any, error)
	Deserialize  func(v any) (any, error)
}

// New returns an instance with nothing registered.
func New() *SuperJSON { return &SuperJSON{} }

// Default is the instance the package-level functions use.
var Default = New()

// RegisterClass sends values of prototype's struct type (or pointers to it)
// as ["class", name], the way superjson.registerClass does, and reads that
// annotation back into a pointer to a new value of the type. allowProps
// limits the fields that are sent (by JSON name).
func (sj *SuperJSON) RegisterClass(prototype any, name string, allowProps ...string) {
	t := reflect.TypeOf(prototype)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if name == "" {
		name = t.Name()
	}
	if sj.classes == nil {
		sj.classes = map[reflect.Type]*classEntry{}
		sj.classByName = map[string]*classEntry{}
	}
	if _, ok := sj.classes[t]; ok {
		return
	}
	entry := &classEntry{name: name, typ: t}
	if len(allowProps) > 0 {
		entry.allow = allowProps
	}
	sj.classes[t] = entry
	sj.classByName[name] = entry
}

// RegisterCustom adds a rule for values c.IsApplicable accepts, sent as
// ["custom", c.Name]. Rules are tried in the order they were registered;
// registering a name again replaces that rule in place.
func (sj *SuperJSON) RegisterCustom(c Custom) {
	for i, existing := range sj.customs {
		if existing.Name == c.Name {
			sj.customs[i] = &c
			return
		}
	}
	sj.customs = append(sj.customs, &c)
}

// RegisterSymbol sends value (any comparable sentinel) as ["symbol", name].
// Its JSON value is null, as for a symbol without a description.
func (sj *SuperJSON) RegisterSymbol(value any, name string) {
	if sj.symbols == nil {
		sj.symbols = map[any]string{}
		sj.symbolByName = map[string]any{}
	}
	sj.symbols[value] = name
	sj.symbolByName[name] = value
}

// AllowErrorProps also sends these fields of errors (by JSON name). name and
// message are always sent.
func (sj *SuperJSON) AllowErrorProps(props ...string) {
	sj.allowedErrorProps = append(sj.allowedErrorProps, props...)
}

func (sj *SuperJSON) transformRegistered(rv reflect.Value) (*transformed, bool, error) {
	if len(sj.classes) > 0 {
		base := rv
		for base.Kind() == reflect.Pointer || base.Kind() == reflect.Interface {
			if base.IsNil() {
				break
			}
			base = base.Elem()
		}
		if base.IsValid() && base.Kind() == reflect.Struct {
			if entry, ok := sj.classes[base.Type()]; ok {
				return &transformed{structToObject(base, entry.allow), []any{"class", entry.name}}, true, nil
			}
		}
	}
	if len(sj.symbols) > 0 && rv.IsValid() && rv.Type().Comparable() {
		if name, ok := sj.symbols[rv.Interface()]; ok {
			return &transformed{nil, []any{"symbol", name}}, true, nil
		}
	}
	if len(sj.customs) > 0 && rv.IsValid() && rv.CanInterface() {
		v := rv.Interface()
		for _, c := range sj.customs {
			if c.IsApplicable(v) {
				out, err := c.Serialize(v)
				if err != nil {
					return nil, false, err
				}
				return &transformed{out, []any{"custom", c.Name}}, true, nil
			}
		}
	}
	return nil, false, nil
}

// Payload is a superjson payload: {"json": ..., "meta": ...}. It marshals to
// and from JSON with encoding/json, so it can sit inside a bigger message
// (a tRPC response, say).
type Payload struct {
	JSON json.RawMessage
	Meta json.RawMessage // empty when there are no annotations
}

// MarshalJSON writes {"json":...,"meta":...}.
func (p Payload) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteString(`{"json":`)
	if len(p.JSON) == 0 {
		b.WriteString("null")
	} else {
		b.Write(p.JSON)
	}
	if len(p.Meta) > 0 {
		b.WriteString(`,"meta":`)
		b.Write(p.Meta)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// UnmarshalJSON reads {"json":...,"meta":...}.
func (p *Payload) UnmarshalJSON(data []byte) error {
	var raw struct {
		JSON json.RawMessage `json:"json"`
		Meta json.RawMessage `json:"meta"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.JSON, p.Meta = raw.JSON, raw.Meta
	if string(p.Meta) == "null" {
		p.Meta = nil
	}
	return nil
}

func (sj *SuperJSON) serializeTree(v any) (*Object, error) {
	e := &encoder{sj: sj, dedupe: sj.Dedupe, seen: map[any]*seenNode{}}
	out, err := e.walk(v, nil, "", false)
	if err != nil {
		return nil, err
	}
	res := &Object{}
	res.Set("json", out)
	meta := &Object{}
	if ann := toRecord(e.ann); ann != nil {
		meta.Set("values", ann)
	}
	if eq := e.equalities(); eq != nil {
		meta.Set("referentialEqualities", eq)
	}
	if meta.Len() > 0 {
		meta.Set("v", 1.0)
		res.Set("meta", meta)
	}
	return res, nil
}

// Marshal writes v as superjson text, the same bytes superjson's stringify writes.
func (sj *SuperJSON) Marshal(v any) ([]byte, error) {
	tree, err := sj.serializeTree(v)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	if err := writeJSON(&b, tree); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

// Serialize turns v into a Payload.
func (sj *SuperJSON) Serialize(v any) (*Payload, error) {
	tree, err := sj.serializeTree(v)
	if err != nil {
		return nil, err
	}
	p := &Payload{}
	var b strings.Builder
	jsonPart, _ := tree.Get("json")
	if err := writeJSON(&b, jsonPart); err != nil {
		return nil, err
	}
	p.JSON = json.RawMessage(b.String())
	if meta, ok := tree.Get("meta"); ok {
		b.Reset()
		if err := writeJSON(&b, meta); err != nil {
			return nil, err
		}
		p.Meta = json.RawMessage(b.String())
	}
	return p, nil
}

// Unmarshal reads superjson text into v, which must be a non-nil pointer.
func (sj *SuperJSON) Unmarshal(data []byte, v any) error {
	value, err := sj.ParseValue(data)
	if err != nil {
		return err
	}
	return sj.assign(value, v)
}

// Deserialize reads a Payload into v, which must be a non-nil pointer.
func (sj *SuperJSON) Deserialize(p *Payload, v any) error {
	value, err := sj.DeserializeValue(p)
	if err != nil {
		return err
	}
	return sj.assign(value, v)
}

// ParseValue reads superjson text into plain Go values that keep everything
// the payload says: *Object for objects (in key order), []any, float64,
// string, bool, nil, Undefined, time.Time, *big.Int, *Map, *Set, *Error,
// RegExp, URL, TypedArray, []byte (Uint8Array), and registered classes and
// custom types. Shared values are shared and cycles are restored. Marshal
// writes such a value back to the same text.
func (sj *SuperJSON) ParseValue(data []byte) (any, error) {
	root, err := parseJSON(data)
	if err != nil {
		return nil, err
	}
	obj, ok := root.(*Object)
	if !ok {
		return nil, fmt.Errorf("superjson: payload must be an object with a json key")
	}
	plain, _ := obj.Get("json")
	meta, _ := obj.Get("meta")
	return sj.deserializeTree(plain, meta)
}

// DeserializeValue is ParseValue for a Payload.
func (sj *SuperJSON) DeserializeValue(p *Payload) (any, error) {
	var plain, meta any
	var err error
	if len(p.JSON) > 0 {
		if plain, err = parseJSON(p.JSON); err != nil {
			return nil, err
		}
	}
	if len(p.Meta) > 0 {
		if meta, err = parseJSON(p.Meta); err != nil {
			return nil, err
		}
	}
	return sj.deserializeTree(plain, meta)
}

// Marshal writes v as superjson text with Default.
func Marshal(v any) ([]byte, error) { return Default.Marshal(v) }

// Unmarshal reads superjson text into v with Default.
func Unmarshal(data []byte, v any) error { return Default.Unmarshal(data, v) }

// Serialize turns v into a Payload with Default.
func Serialize(v any) (*Payload, error) { return Default.Serialize(v) }

// Deserialize reads a Payload into v with Default.
func Deserialize(p *Payload, v any) error { return Default.Deserialize(p, v) }

// ParseValue reads superjson text into plain Go values with Default.
func ParseValue(data []byte) (any, error) { return Default.ParseValue(data) }
