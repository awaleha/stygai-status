package kv

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/awaleha/stygai-status/internal/snapshot"
)

func testSnapshot() snapshot.Snapshot {
	return snapshot.Snapshot{
		Schema:      2,
		Seq:         7,
		GeneratedAt: time.Date(2026, 12, 1, 14, 32, 10, 0, time.UTC),
		Version:     "test",
		Ticker: []snapshot.TickerStory{{
			Key:   "machine",
			Label: "machine",
			Items: []snapshot.TickerItem{
				{Key: "temp", Label: "temp", Value: "41", Unit: "°C"},
				{Key: "cpu", Label: "cpu", Value: "4", Unit: "%", Tone: "ok"},
			},
		}},
	}
}

func TestPublishRequestShapeAndSuccess(t *testing.T) {
	type captured struct {
		method      string
		path        string
		auth        string
		contentType string
		body        []byte
	}
	reqs := make(chan captured, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		reqs <- captured{
			method:      r.Method,
			path:        r.URL.Path,
			auth:        r.Header.Get("Authorization"),
			contentType: r.Header.Get("Content-Type"),
			body:        body,
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"success":true,"errors":[],"result":null}`))
	}))
	defer srv.Close()

	snap := testSnapshot()
	c := New(srv.URL, "acct123", "ns456", "status", "tok-secret")

	if err := c.Publish(context.Background(), snap); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	got := <-reqs
	if got.method != http.MethodPut {
		t.Errorf("method = %q, want PUT", got.method)
	}
	wantPath := "/accounts/acct123/storage/kv/namespaces/ns456/values/status"
	if got.path != wantPath {
		t.Errorf("path = %q, want %q", got.path, wantPath)
	}
	if got.auth != "Bearer tok-secret" {
		t.Errorf("Authorization = %q, want %q", got.auth, "Bearer tok-secret")
	}
	if got.contentType != "application/octet-stream" {
		t.Errorf("Content-Type = %q, want application/octet-stream", got.contentType)
	}

	if strings.Contains(string(got.body), `"footer"`) {
		t.Errorf("body carries a footer key: %s", got.body)
	}
	var sent snapshot.Snapshot
	if err := json.Unmarshal(got.body, &sent); err != nil {
		t.Fatalf("decode sent snapshot: %v", err)
	}
	if sent.Schema != snap.Schema || sent.Seq != snap.Seq || sent.Version != snap.Version {
		t.Errorf("sent envelope = %+v, want schema/seq/version from %+v", sent, snap)
	}
	if len(sent.Ticker) != 1 || sent.Ticker[0].Key != "machine" || len(sent.Ticker[0].Items) != 2 {
		t.Errorf("sent ticker = %+v, want one machine story with two items", sent.Ticker)
	}
	if sent.Ticker[0].Items[0] != snap.Ticker[0].Items[0] || sent.Ticker[0].Items[1] != snap.Ticker[0].Items[1] {
		t.Errorf("sent items = %+v, want %+v", sent.Ticker[0].Items, snap.Ticker[0].Items)
	}

	wantBody, _ := json.Marshal(snap)
	if string(got.body) != string(wantBody) {
		t.Errorf("sent body = %s, want snapshot JSON %s", got.body, wantBody)
	}
}

func TestPublishAPIErrors(t *testing.T) {
	long := strings.Repeat("x", 250)
	cases := []struct {
		name        string
		status      int
		body        string
		wantStatus  int
		wantMsg     string
		wantPerm    bool
		checkSuffix bool
	}{
		{
			name:       "401 permanent",
			status:     http.StatusUnauthorized,
			body:       `{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`,
			wantStatus: http.StatusUnauthorized,
			wantMsg:    "code 10000: Authentication error",
			wantPerm:   true,
		},
		{
			name:       "500 transient",
			status:     http.StatusInternalServerError,
			body:       `{"success":false,"errors":[{"code":7003,"message":"Could not route to namespace"}]}`,
			wantStatus: http.StatusInternalServerError,
			wantMsg:    "code 7003: Could not route to namespace",
			wantPerm:   false,
		},
		{
			name:       "200 success false",
			status:     http.StatusOK,
			body:       `{"success":false,"errors":[{"code":1234,"message":"boom"}]}`,
			wantStatus: http.StatusOK,
			wantMsg:    "code 1234: boom",
			wantPerm:   false,
		},
		{
			name:       "multiple errors joined",
			status:     http.StatusBadRequest,
			body:       `{"success":false,"errors":[{"code":1,"message":"a"},{"code":2,"message":"b"}]}`,
			wantStatus: http.StatusBadRequest,
			wantMsg:    "code 1: a; code 2: b",
			wantPerm:   true,
		},
		{
			name:       "200 non-json body falls back to trimmed body",
			status:     http.StatusOK,
			body:       "upstream exploded",
			wantStatus: http.StatusOK,
			wantMsg:    "upstream exploded",
			wantPerm:   false,
		},
		{
			name:       "204 empty body",
			status:     http.StatusNoContent,
			body:       "",
			wantStatus: http.StatusNoContent,
			wantMsg:    "empty response body",
			wantPerm:   false,
		},
		{
			name:        "long non-json body is truncated",
			status:      http.StatusBadGateway,
			body:        long,
			wantStatus:  http.StatusBadGateway,
			wantMsg:     strings.Repeat("x", 200) + "...",
			wantPerm:    false,
			checkSuffix: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c := New(srv.URL, "acct", "ns", "status", "tok")
			err := c.Publish(context.Background(), testSnapshot())
			if err == nil {
				t.Fatal("Publish returned nil, want error")
			}

			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("error type = %T, want *APIError (%v)", err, err)
			}
			if apiErr.Status != tc.wantStatus {
				t.Errorf("Status = %d, want %d", apiErr.Status, tc.wantStatus)
			}
			if apiErr.Error() != tc.wantMsg {
				t.Errorf("message = %q, want %q", apiErr.Error(), tc.wantMsg)
			}
			if apiErr.Permanent() != tc.wantPerm {
				t.Errorf("Permanent() = %v, want %v", apiErr.Permanent(), tc.wantPerm)
			}

			var p interface{ Permanent() bool }
			if !errors.As(err, &p) {
				t.Fatalf("error does not match the publisher's permanent interface: %v", err)
			}
			if p.Permanent() != tc.wantPerm {
				t.Errorf("interface Permanent() = %v, want %v", p.Permanent(), tc.wantPerm)
			}
		})
	}
}

func TestPublishContextTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	c := New(srv.URL, "acct", "ns", "status", "tok")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	err := c.Publish(ctx, testSnapshot())
	if err == nil {
		t.Fatal("Publish returned nil, want context deadline error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want errors.Is(context.DeadlineExceeded)", err)
	}
	var p interface{ Permanent() bool }
	if errors.As(err, &p) && p.Permanent() {
		t.Errorf("context timeout marked permanent: %v", err)
	}
}
