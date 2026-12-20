// Command trpc shows a Go client talking to a tRPC router that uses the
// superjson transformer, without a network call:
//
//	go run ./examples/trpc
package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	superjson "github.com/Abdulmoueed6Alvi/go-superjson"
)

type ListInput struct {
	Since time.Time           `json:"since"`
	Tags  map[string]struct{} `json:"tags"`
}

type Post struct {
	ID        uint64    `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
}

func main() {
	// A query's input goes in the URL as a superjson payload.
	input, err := superjson.Marshal(ListInput{
		Since: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Tags:  map[string]struct{}{"go": {}},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("GET /api/trpc/post.list?input=" + url.QueryEscape(string(input)))

	// The answer is {"result":{"data": <superjson payload>}}.
	body := []byte(`{"result":{"data":{"json":[{"id":"12345678901234567890","title":"Hi",` +
		`"createdAt":"2026-12-02T10:00:00.000Z"}],"meta":{"values":{"0.id":["bigint"],"0.createdAt":["Date"]},"v":1}}}}`)
	var envelope struct {
		Result struct {
			Data superjson.Payload `json:"data"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		panic(err)
	}
	var posts []Post
	if err := superjson.Deserialize(&envelope.Result.Data, &posts); err != nil {
		panic(err)
	}
	for _, p := range posts {
		fmt.Println(p.ID, p.Title, p.CreatedAt.Format(time.RFC3339))
	}
}
