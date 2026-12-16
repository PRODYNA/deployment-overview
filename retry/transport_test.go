package retry

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTransport(t *testing.T) {
	tests := map[string]struct {
		method     string
		failures   int
		status     int
		header     map[string]string
		wantStatus int
		wantCalls  int
	}{
		"recovers from server errors":        {http.MethodGet, 2, 502, nil, 200, 3},
		"gives up":                           {http.MethodGet, 99, 503, nil, 503, 5},
		"retries rate limits":                {http.MethodGet, 1, 403, map[string]string{"Retry-After": "0"}, 200, 2},
		"does not wait for long rate limits": {http.MethodGet, 1, 403, map[string]string{"Retry-After": "3600"}, 403, 1},
		"does not retry missing permissions": {http.MethodGet, 1, 403, nil, 403, 1},
		"does not retry not found":           {http.MethodGet, 1, 404, nil, 404, 1},
		"does not retry writes":              {http.MethodPost, 1, 500, nil, 500, 1},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls <= test.failures {
					for key, value := range test.header {
						w.Header().Set(key, value)
					}
					w.WriteHeader(test.status)
				}
			}))
			defer server.Close()
			client := &http.Client{Transport: &Transport{Base: http.DefaultTransport, Attempts: 5, Backoff: time.Millisecond}}
			request, _ := http.NewRequest(test.method, server.URL, nil)
			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != test.wantStatus || calls != test.wantCalls {
				t.Errorf("status %d after %d calls, want %d after %d", response.StatusCode, calls, test.wantStatus, test.wantCalls)
			}
		})
	}
}
