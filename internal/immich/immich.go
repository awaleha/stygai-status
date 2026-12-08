package immich

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type Stats struct {
	Photos *int
}

type Client struct {
	baseUrl string
	key     string
	http    *http.Client
}

func New(baseUrl, key string) *Client {
	return &Client{
		baseUrl: baseUrl,
		key:     key,
		http:    &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *Client) Photos(ctx context.Context) (*int, error) {
	if c.baseUrl == "" || c.key == "" {
		return nil, nil
	}
	body := struct {
		Type string `json:"type"`
	}{
		Type: "IMAGE",
	}
	bodyM, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshaling POST body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.baseUrl+"/api/search/statistics", bytes.NewReader(bodyM))
	if err != nil {
		return nil, fmt.Errorf("creating http request: %w", err)
	}
	req.Header.Set("X-Api-Key", c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode > http.StatusMultipleChoices {
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("reading response: %w", err)
		}
		return nil, fmt.Errorf("unexpected status %s: %s", resp.Status, string(raw))
	}
	total := struct {
		Total int `json:"total"`
	}{}
	if err := json.NewDecoder(resp.Body).Decode(&total); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}

	return &total.Total, nil
}

func (c *Client) Collect(ctx context.Context) (Stats, error) {
	// call each dep once; a failed count stays nil
	// a missing key disables the source; an API failure drops its item
	photoCount, err := c.Photos(ctx)
	if err != nil {
		return Stats{}, err
	}
	return Stats{Photos: photoCount}, nil
}
