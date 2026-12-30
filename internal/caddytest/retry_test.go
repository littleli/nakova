package caddytest

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReloadClientRetries(t *testing.T) {
	for _, tc := range []struct {
		name, method           string
		replayable             bool
		status, failures, want int
	}{
		{"get-reconnect", "GET", true, 200, 1, 2},
		{"post-theme-replay", "POST", true, 200, 1, 2},
		{"post-no-replay", "POST", false, 200, 1, 1},
		{"bounded", "GET", true, 200, 10, 3},
		{"http-error", "GET", true, 500, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			v := themeVisitor{client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if tc.method == "POST" {
					body, err := io.ReadAll(r.Body)
					r.Body.Close()
					if err != nil || string(body) != "theme=mint-tea" {
						t.Fatalf("request body was not replayed: %q %v", body, err)
					}
				}
				if calls <= tc.failures {
					return nil, io.EOF
				}
				return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("complete")), Request: r}, nil
			})}}
			var body io.Reader
			if tc.method == "POST" {
				body = strings.NewReader("theme=mint-tea")
			}
			req, _ := http.NewRequest(tc.method, "http://example.invalid/", body)
			if tc.replayable && tc.method == "POST" {
				req.Header.Set("Idempotency-Key", "theme-mint-tea")
			}
			response, err := v.do(req)
			if response != nil {
				response.Body.Close()
			}
			if calls != tc.want {
				t.Fatalf("%d attempts; want %d", calls, tc.want)
			}
			if tc.failures >= tc.want && err == nil {
				t.Fatal("transport failure was hidden")
			}
			if tc.status == 500 && (err != nil || response.StatusCode != 500) {
				t.Fatal("HTTP failure was retried or hidden")
			}
		})
	}
	calls := 0
	v := themeVisitor{client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF)), Request: r}, nil
	})}}
	if _, _, err := v.get("http://example.invalid", "/"); err == nil || calls != 1 {
		t.Fatalf("truncated response retried/hidden: %d attempts, %v", calls, err)
	}
}
