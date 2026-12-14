// Package follow reads a checksum database and verifies what it reads.
package follow

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// maxBody bounds a response; tiles and checkpoints are far smaller.
const maxBody = 8 << 20

// backoff is the wait before each retry of a 429 or 5xx response.
var backoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

// A Client fetches paths from a checksum database or a mirror of one.
// Nothing it returns is trusted until verified.
type Client struct {
	URL  string
	HTTP *http.Client
}

// Get returns the body at path, retrying responses that ask for it.
func (c *Client) Get(ctx context.Context, path string) ([]byte, error) {
	url := strings.TrimSuffix(c.URL, "/") + "/" + path
	for attempt := 0; ; attempt++ {
		body, status, err := c.get(ctx, url)
		if err != nil {
			return nil, err
		}
		if status/100 == 2 {
			return body, nil
		}
		if (status != http.StatusTooManyRequests && status < 500) || attempt == len(backoff) {
			return nil, fmt.Errorf("GET %s: %s", url, http.StatusText(status))
		}
		select {
		case <-time.After(backoff[attempt]):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (c *Client) get(ctx context.Context, url string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "tlogwatch")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, 0, fmt.Errorf("GET %s: %w", url, err)
	}
	return body, resp.StatusCode, nil
}
