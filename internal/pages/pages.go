package pages

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type Stats struct {
	Builds *int
}

type Client struct {
	baseURL string
	account string
	project string
	token   string
	http    *http.Client
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type deploymentsResponse struct {
	Success    bool              `json:"success"`
	Errors     []apiError        `json:"errors"`
	Result     []json.RawMessage `json:"result"`
	ResultInfo *struct {
		TotalCount *int `json:"total_count"`
	} `json:"result_info"`
}

func New(baseURL, account, project, token string) *Client {
	return &Client{
		baseURL: baseURL,
		account: account,
		project: project,
		token:   token,
		http:    &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *Client) deploymentsPage(ctx context.Context, page, perPage int) (deploymentsResponse, error) {
	
	u := fmt.Sprintf("%s/accounts/%s/pages/projects/%s/deployments?env=production&page=%d&per_page=%d",
		c.baseURL, c.account, c.project, page, perPage)
		
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return deploymentsResponse{}, fmt.Errorf("pages: creating request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return deploymentsResponse{}, fmt.Errorf("pages: executing request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return deploymentsResponse{}, fmt.Errorf("pages: reading response: %w", err)
		}
		switch {
		case resp.StatusCode == 401 || resp.StatusCode == 403:
			return deploymentsResponse{}, fmt.Errorf("pages: auth failed (%s): check CF_API_TOKEN scopes and account: %s", resp.Status, body)
		case resp.StatusCode == 404:
			return deploymentsResponse{}, fmt.Errorf("pages: project %q not found in account %s (%s): %s", c.project, c.account, resp.Status, body)
		case resp.StatusCode == 429:
			return deploymentsResponse{}, fmt.Errorf("pages: rate limited (%s): %s", resp.Status, body)
		case resp.StatusCode >= 500:
			return deploymentsResponse{}, fmt.Errorf("pages: upstream failure (%s): %s", resp.Status, body)
		default:
			return deploymentsResponse{}, fmt.Errorf("pages: unexpected status (%s): %s", resp.Status, body)
		}
	}

	var dep deploymentsResponse
	if err := json.NewDecoder(resp.Body).Decode(&dep); err != nil {
		return deploymentsResponse{}, fmt.Errorf("pages: decoding response: %w", err)
	}
	if !dep.Success {
		if len(dep.Errors) > 0 {
			return deploymentsResponse{}, fmt.Errorf("pages: API error %d: %s",
				dep.Errors[0].Code, dep.Errors[0].Message)
		}
		return deploymentsResponse{}, fmt.Errorf("pages: API error: success=false with no errors")
	}

	return dep, nil
}

func (c *Client) Builds(ctx context.Context) (*int, error) {
	if c.baseURL == "" || c.account == "" || c.project == "" || c.token == "" {
		return nil, nil
	}
	r, err := c.deploymentsPage(ctx, 1, 1)
	if err != nil {
		return nil, err
	}
	if r.ResultInfo != nil && r.ResultInfo.TotalCount != nil {
		return r.ResultInfo.TotalCount, nil
	}

	const maxPages = 100
	sum := 0
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, fmt.Errorf("pages: pagination exceeded %d pages", maxPages)
		}
		r, err := c.deploymentsPage(ctx, page, 25)
		if err != nil {
			return nil, err
		}
		sum += len(r.Result)
		if len(r.Result) < 25 {
			break
		}
	}
	return &sum, nil
}

func (c *Client) Collect(ctx context.Context) (Stats, error) {
	buildCount, err := c.Builds(ctx)

	if err != nil {
		return Stats{}, err
	}
	return Stats{Builds: buildCount}, nil
}
