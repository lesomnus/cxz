package hostadmin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTopics(t *testing.T) {
	type in struct{ Name string }
	left := false
	topics := Topics{
		"b": Change(64, func(ctx context.Context, v in) (in, string, error) {
			left = ctx.Err() != nil
			switch v.Name {
			case "refused":
				return v, "", Refuse(http.StatusConflict, "it is in use")
			case "broken":
				return v, "half\r\nInjected: done", errors.New("the rest failed")
			}
			return v, "b is " + v.Name, nil
		}),
		"a": Read(func(*http.Request) (int, error) { return 1, nil }),
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
		answer, said       string
	}{
		{"GET", "/host/", "", 200, `{"topics":["a","b"]}`, ""},
		{"GET", "/host/a", "", 200, "1", ""},
		{"GET", "/host/c", "", 404, "404 page not found", ""},
		{"PUT", "/host/b", `{"name":"new"}`, 200, `{"Name":"new"}`, "b is new"},
		{"PUT", "/host/b", `{"name":"refused"}`, 409, `{"message":"it is in use"}`, ""},
		{"PUT", "/host/b", `{"name":"broken"}`, 500, `{"message":"the rest failed"}`, "half Injected: done"},
		{"PUT", "/host/b", `{"other":1}`, 400, `{"message":"invalid or oversized request"}`, ""},
		{"PUT", "/host/b", `{"name":"x"} {}`, 400, `{"message":"invalid or oversized request"}`, ""},
		{"PUT", "/host/b", `{"name":"` + strings.Repeat("x", 64) + `"}`, 400, `{"message":"invalid or oversized request"}`, ""},
	} {
		// The browser is gone before the change is made.
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		w := httptest.NewRecorder()
		topics.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)).WithContext(ctx))
		if w.Code != tc.status || strings.TrimSpace(w.Body.String()) != tc.answer || w.Header().Get(ChangeHeader) != tc.said {
			t.Errorf("%s %s %s: %d %s %v", tc.method, tc.path, tc.body, w.Code, w.Body, w.Header())
		}
	}
	if left {
		t.Error("a change ended with the browser that asked for it")
	}
}
