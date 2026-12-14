package kv

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/awaleha/stygai-status/internal/snapshot"
)

type Client struct {
	baseURL   string
	account   string
	namespace string
	key       string
	token     string
	http      *http.Client
}

func New(baseURL string, account string, namespace string, key string, token string) *Client {
	return &Client{
		baseURL:   baseURL,
		account:   account,
		namespace: namespace,
		key:       key,
		token:     token,
		http:      &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *Client) Publish(ctx context.Context, snap snapshot.Snapshot) error {

	u, err := url.JoinPath(c.baseURL, "accounts", url.PathEscape(c.account), "storage", "kv", "namespaces", url.PathEscape(c.namespace), "values", url.PathEscape(c.key))
	if err != nil {
		return fmt.Errorf("url formatting: %w", err)
	}
	reqBody, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("marshalling snapshot: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(reqBody))
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading resp body: %w", err)
	}
	var apienv apiEnvelope
	json.Unmarshal(respBody, &apienv)

	if resp.StatusCode == http.StatusOK && apienv.Success {
		return nil
	}

	return &APIError{Status: resp.StatusCode, Message: apiMessage(respBody)}

}

type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Permanent() bool {
	return e.Status >= 400 && e.Status < 500
}

func (e *APIError) Error() string {
	return e.Message
}

type apiEnvelope struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
}

func apiMessage(data []byte) string {

	var apienv apiEnvelope
	json.Unmarshal(data, &apienv)

	var errorMsgs []string
	for _, e := range apienv.Errors {
		temp := fmt.Sprintf("code %d: %s", e.Code, e.Message)
		errorMsgs = append(errorMsgs, temp)
	}

	msg := strings.Join(errorMsgs, "; ")
	if msg != "" {
		return msg
	}
	body := strings.TrimSpace(string(data))
	if body == "" {
		return "empty response body"
	}
	const maxLen = 200
	if r := []rune(body); len(r) > maxLen {
		body = string(r[:maxLen]) + "..."
	}
	return body
}
