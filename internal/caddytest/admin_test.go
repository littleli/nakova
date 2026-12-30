package caddytest

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Reapplying the same complete configuration is safe when /load loses its
// connection before returning headers. Never retry HTTP failures or body errors.
func postConfig(client *http.Client, target string, config []byte) (*http.Response, error) {
	req, err := http.NewRequest("POST", target, bytes.NewReader(config))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", fmt.Sprintf("nakova-config-%x", sha256.Sum256(config)))
	return reloadRequest(client, req)
}

func TestAdminReloadRetries(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		failures, status, want int
	}{
		{"lost-connection", 1, 200, 2},
		{"bounded", 4, 200, 3},
		{"rejected-config", 0, 400, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const config = `{"apps":{"http":{"servers":{}}}}`
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				body, err := io.ReadAll(r.Body)
				r.Body.Close()
				if err != nil || string(body) != config || r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Idempotency-Key") == "" {
					t.Fatalf("configuration request was changed: %q, %v", body, err)
				}
				if calls <= tc.failures {
					return nil, io.EOF
				}
				return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("complete")), Request: r}, nil
			})}
			response, err := postConfig(client, "http://example.invalid/load", []byte(config))
			if response != nil {
				response.Body.Close()
			}
			if calls != tc.want || (err != nil) != (tc.failures >= tc.want) {
				t.Fatalf("%d attempts, %v", calls, err)
			}
			if err == nil && response.StatusCode != tc.status {
				t.Fatalf("HTTP failure was hidden: %d", response.StatusCode)
			}
		})
	}
}
