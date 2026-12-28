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
}

func NewDownstreamClient(orderURL, inventoryURL string, timeout time.Duration) *DownstreamClient {
	return &DownstreamClient{
		orderURL:     strings.TrimRight(orderURL, "/"),
		inventoryURL: strings.TrimRight(inventoryURL, "/"),
		timeout:      timeout,
	}
}

func (c *DownstreamClient) Do(method, url string, body []byte) (int, []byte, error) {
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, url, reader)
	if err != nil {
		return 0, nil, err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, data, nil
}
