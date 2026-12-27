package kube

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

type answers func(*http.Request) (*http.Response, error)

func (f answers) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// An answer can come in the moment the caller gives up, and it can be one to
// having given up. The caller is told that its time is over, and not that.
func TestAnAnswerToAnAbandonedRequest(t *testing.T) {
	for name, answer := range map[string]http.Response{
		"nothing": {StatusCode: 200},
		"timeout": {StatusCode: 504},
	} {
		c, err := New(Config{Server: "https://unused", Namespace: "ns"})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		// As net/http does with an answer that is there when the context ends.
		c.http.Transport = answers(func(r *http.Request) (*http.Response, error) {
			cancel()
			res := answer
			res.Body, res.Request = http.NoBody, r
			return &res, nil
		})
		var out map[string]any
		if err = c.Get(ctx, c.Path("pods", "x"), &out); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
