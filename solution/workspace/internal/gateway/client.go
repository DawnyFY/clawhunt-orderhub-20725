package gateway

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"time"
)

type DownstreamClient struct {
	orderURL     string
	inventoryURL string
	timeout      time.Duration
	httpClient   *http.Client
}

func NewDownstreamClient(orderURL, inventoryURL string, timeout time.Duration) *DownstreamClient {
	return &DownstreamClient{
		orderURL:     strings.TrimRight(orderURL, "/"),
		inventoryURL: strings.TrimRight(inventoryURL, "/"),
		timeout:      timeout,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (c *DownstreamClient) Do(ctx context.Context, method, targetURL string, headers http.Header, body []byte) (int, []byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, targetURL, reader)
	if err != nil {
		return 0, nil, err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, vals := range headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, data, nil
}
