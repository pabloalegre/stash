package stashbox

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func newTestRetryClient() *http.Client {
	return &http.Client{Transport: &retryTransport{
		base:  http.DefaultTransport,
		sleep: func(ctx context.Context, d time.Duration) error { return nil },
	}}
}

func TestRetryTransport(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		failures  int
		status    int
		wantCalls int32
		wantCode  int
	}{
		{"query recovers after 503", `{"query":"query FindScenes {}"}`, 2, http.StatusServiceUnavailable, 3, http.StatusOK},
		{"query recovers after 429", `{"query":"query FindScenes {}"}`, 1, http.StatusTooManyRequests, 2, http.StatusOK},
		{"query gives up after max retries", `{"query":"query FindScenes {}"}`, 10, http.StatusBadGateway, maxRetries + 1, http.StatusBadGateway},
		{"mutation is not retried", `{"query":"mutation SubmitFingerprint {}"}`, 1, http.StatusServiceUnavailable, 1, http.StatusServiceUnavailable},
		{"client error is not retried", `{"query":"query FindScenes {}"}`, 1, http.StatusBadRequest, 1, http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := atomic.AddInt32(&calls, 1)
				b, _ := io.ReadAll(r.Body)
				assert.Equal(t, tt.body, string(b), "body must be resent intact")
				if int(n) <= tt.failures {
					w.WriteHeader(tt.status)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			resp, err := newTestRetryClient().Post(srv.URL, "application/json", strings.NewReader(tt.body))
			if assert.NoError(t, err) {
				resp.Body.Close()
				assert.Equal(t, tt.wantCode, resp.StatusCode)
			}
			assert.Equal(t, tt.wantCalls, atomic.LoadInt32(&calls))
		})
	}
}

func TestRetryDelayHonoursRetryAfter(t *testing.T) {
	resp := &http.Response{Header: http.Header{"Retry-After": []string{"7"}}}
	assert.Equal(t, 7*time.Second, retryDelay(0, resp))
	assert.Equal(t, retryBaseDelay, retryDelay(0, nil))
	assert.Equal(t, retryBaseDelay*4, retryDelay(2, nil))
	assert.Equal(t, maxRetryDelay, retryDelay(0, &http.Response{Header: http.Header{"Retry-After": []string{"600"}}}))
}

func TestRetryTransportNoHost(t *testing.T) {
	var calls int32
	tr := &retryTransport{
		base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			atomic.AddInt32(&calls, 1)
			return nil, errors.New(`unsupported protocol scheme ""`)
		}),
		sleep: func(ctx context.Context, d time.Duration) error { return nil },
	}
	req, _ := http.NewRequest(http.MethodGet, "", nil)
	_, err := tr.RoundTrip(req)
	assert.Error(t, err)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls))
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
