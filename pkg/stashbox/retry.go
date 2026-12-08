package stashbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/stashapp/stash/pkg/logger"
)

const (
	// requestTimeout bounds a single stash-box request, so that a stalled
	// connection cannot hang a task forever.
	requestTimeout = 90 * time.Second
	// maxRetries is the number of times a failed query is retried.
	maxRetries = 3
	// retryBaseDelay is the wait before the first retry; it doubles each time.
	retryBaseDelay = 2 * time.Second
	// maxRetryDelay caps the wait between retries, including Retry-After.
	maxRetryDelay = 60 * time.Second
)

var mutationRE = regexp.MustCompile(`"query"\s*:\s*"\s*mutation\b`)

// retryTransport retries stash-box queries that fail with a network error,
// a 429 or a 5xx response. Mutations are never retried, because the server
// may have applied them before failing.
type retryTransport struct {
	base http.RoundTripper
	// sleep waits for d or until ctx is done; replaced in tests
	sleep func(ctx context.Context, d time.Duration) error
}

func newRetryHTTPClient() *http.Client {
	return &http.Client{
		Transport: &retryTransport{
			base:  http.DefaultTransport,
			sleep: sleepContext,
		},
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func isRetryableStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, http.StatusInternalServerError:
		return true
	}
	return false
}

func retryDelay(attempt int, resp *http.Response) time.Duration {
	d := retryBaseDelay << attempt
	if resp != nil {
		if s := resp.Header.Get("Retry-After"); s != "" {
			if secs, err := strconv.Atoi(s); err == nil && secs >= 0 {
				d = time.Duration(secs) * time.Second
			}
		}
	}
	return min(d, maxRetryDelay)
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		req.Body.Close()
		if err != nil {
			return nil, err
		}
	}

	// a request without a host (an empty image URL) can never succeed
	retryable := !mutationRE.Match(body) && req.URL != nil && req.URL.Host != ""
	ctx := req.Context()

	for attempt := 0; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		r := req.Clone(attemptCtx)
		if body != nil {
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
		}

		resp, err := t.base.RoundTrip(r)
		if err != nil {
			cancel()
		} else {
			// release the attempt's context once the body is closed
			resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
		}

		failed := err != nil || isRetryableStatus(resp.StatusCode)
		if !failed || !retryable || attempt >= maxRetries || ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return resp, err
		}

		delay := retryDelay(attempt, resp)
		reason := ""
		if err != nil {
			reason = err.Error()
		} else {
			reason = fmt.Sprintf("HTTP %d", resp.StatusCode)
			// drain so the connection can be reused
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}

		logger.Warnf("stash-box request to %s failed (%s), retrying in %s (%d/%d)", req.URL.Host, reason, delay, attempt+1, maxRetries)

		if err := t.sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}
