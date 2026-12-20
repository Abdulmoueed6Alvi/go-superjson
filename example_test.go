package superjson_test

import (
	"fmt"
	"time"

	superjson "github.com/Abdulmoueed6Alvi/go-superjson"
)

func ExampleMarshal() {
	type Event struct {
		Name string              `json:"name"`
		At   time.Time           `json:"at"`
		Tags map[string]struct{} `json:"tags"`
	}
	out, _ := superjson.Marshal(Event{
		Name: "launch",
		At:   time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC),
		Tags: map[string]struct{}{"go": {}},
	})
	fmt.Println(string(out))
	// Output:
	// {"json":{"name":"launch","at":"2026-12-20T09:00:00.000Z","tags":["go"]},"meta":{"values":{"at":["Date"],"tags":["set"]},"v":1}}
}

func ExampleUnmarshal() {
	// What superjson.stringify({ id: 12345678901234567890n, seen: new Date(0) }) writes.
	text := `{"json":{"id":"12345678901234567890","seen":"1970-01-01T00:00:00.000Z"},"meta":{"values":{"id":["bigint"],"seen":["Date"]},"v":1}}`
	var v struct {
		ID   uint64    `json:"id"`
		Seen time.Time `json:"seen"`
	}
	if err := superjson.Unmarshal([]byte(text), &v); err != nil {
		panic(err)
	}
	fmt.Println(v.ID, v.Seen.Year())
	// Output:
	// 12345678901234567890 1970
}

func ExampleParseValue() {
	text := `{"json":[[{"id":1},"first"]],"meta":{"values":["map"],"v":1}}`
	v, _ := superjson.ParseValue([]byte(text))
	m := v.(*superjson.Map)
	m.Range(func(key, value any) bool {
		id, _ := key.(*superjson.Object).Get("id")
		fmt.Println(id, value)
		return true
	})
	// Output:
	// 1 first
}
