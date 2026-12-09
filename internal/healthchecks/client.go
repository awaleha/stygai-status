package healthchecks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

type Check struct {
	UUID     string     `json:"uuid"`
	Name     string     `json:"name"`
	Status   string     `json:"status"`
	LastPing *time.Time `json:"last_ping"`
	Tags     string     `json:"tags"`
	NPings   int        `json:"n_pings"`
}

type Client struct {
	baseUrl string
	key     string
	http    *http.Client
}

type Ping struct {
	Type string     `json:"type"`
	Date *time.Time `json:"date"`
	N    int        `json:"n"`
}

type checksResponse struct {
	Checks []Check `json:"checks"`
}

type pingsResponse struct {
	Pings []Ping `json:"pings"`
}

var ErrBadRequest = errors.New("bad request")
var ErrNotFound = errors.New("not found")
var ErrBadGateway = errors.New("invalid response from server")
var ErrInternal = errors.New("internal server error")
var ErrUnavailable = errors.New("service unavailable")
var ErrNotConfigured = errors.New("healthchecks not configured")

func New(baseUrl, key string) *Client {
	c := &http.Client{
		Timeout: 10 * time.Second,
	}
	return &Client{baseUrl, key, c}
}

func (c *Client) ByName(ctx context.Context, name string) (Check, error) {
	list, err := c.List(ctx)
	if err != nil {
		return Check{}, err
	}
	for _, c := range list {
		if c.Name == name {
			return c, nil
		}
	}
	return Check{}, fmt.Errorf("healthcheck [%s] %w", name, ErrNotFound)
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	if c.baseUrl == "" || c.key == "" {
		return ErrNotConfigured
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseUrl+path, nil)
	if err != nil {
		return fmt.Errorf("creating request: %w, %w", ErrBadRequest, err)
	}

	req.Header.Set("X-Api-Key", c.key)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("executing request: %w, %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode > http.StatusMultipleChoices {
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return fmt.Errorf("reading response: %w, %w", ErrInternal, err)
		}
		return fmt.Errorf("%w {status:%s, body:%s}", ErrBadGateway, resp.Status, string(body))
	}

	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decoding response: %w, %w", ErrInternal, err)
	}
	return nil
}

func (c *Client) List(ctx context.Context) ([]Check, error) {
	var r checksResponse
	if err := c.getJSON(ctx, "/api/v3/checks/", &r); err != nil {
		return nil, err
	}
	return r.Checks, nil
}

func (c *Client) Pings(ctx context.Context, uuid string) ([]Ping, error) {
	var r pingsResponse
	if err := c.getJSON(ctx, "/api/v3/checks/"+uuid+"/pings/", &r); err != nil {
		return nil, err
	}
	return r.Pings, nil
}
