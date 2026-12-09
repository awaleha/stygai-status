package pages

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	testAccount = "acct123"
	testProject = "personal-website"
	testToken   = "test-token"
)

func deploymentsPath() string {
	return "/accounts/" + testAccount + "/pages/projects/" + testProject + "/deployments"
}

func resultJSON(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = `{"id":"00000000-0000-0000-0000-000000000000"}`
	}
	return "[" + strings.Join(items, ",") + "]"
}

// writeOK writes a successful deployments response. total adds total_count to
// result_info when non-nil; when nil, total_count is absent (the fallback case).
func writeOK(w http.ResponseWriter, page, perPage, n int, total *int) {
	w.Header().Set("Content-Type", "application/json")
	info := fmt.Sprintf(`{"page":%d,"per_page":%d,"count":%d`, page, perPage, n)
	if total != nil {
		info += fmt.Sprintf(`,"total_count":%d`, *total)
	}
	info += "}"
	fmt.Fprintf(w, `{"success":true,"errors":[],"result":%s,"result_info":%s}`, resultJSON(n), info)
}

func ptrInt(i int) *int { return &i }

func TestBuildsFastPath(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if got := r.URL.Path; got != deploymentsPath() {
			t.Errorf("path = %q, want %q", got, deploymentsPath())
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q, want Bearer %s", got, testToken)
		}
		q := r.URL.Query()
		if got := q.Get("env"); got != "production" {
			t.Errorf("env = %q, want production", got)
		}
		if got := q.Get("page"); got != "1" {
			t.Errorf("page = %q, want 1", got)
		}
		if got := q.Get("per_page"); got != "1" {
			t.Errorf("per_page = %q, want 1", got)
		}
		writeOK(w, 1, 1, 1, ptrInt(16))
	}))
	defer srv.Close()

	builds, err := New(srv.URL, testAccount, testProject, testToken).Builds(context.Background())
	if err != nil {
		t.Fatalf("Builds: %v", err)
	}
	if builds == nil || *builds != 16 {
		t.Fatalf("Builds = %v, want 16", builds)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
}

func TestBuildsZeroTotal(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeOK(w, 1, 1, 0, ptrInt(0))
	}))
	defer srv.Close()

	builds, err := New(srv.URL, testAccount, testProject, testToken).Builds(context.Background())
	if err != nil {
		t.Fatalf("Builds: %v", err)
	}
	if builds == nil || *builds != 0 {
		t.Fatalf("Builds = %v, want pointer to 0", builds)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("requests = %d, want 1 (zero is a real count)", got)
	}
}

func TestBuildsFallback(t *testing.T) {
	tests := []struct {
		name           string
		omitResultInfo bool
		counts         map[string]int // page -> rows at per_page=25
		want           int
		wantRequests   []string
	}{
		{
			name:         "short last page",
			counts:       map[string]int{"1": 25, "2": 25, "3": 10},
			want:         60,
			wantRequests: []string{"1/1", "25/1", "25/2", "25/3"},
		},
		{
			name:         "exact multiple stops on empty page",
			counts:       map[string]int{"1": 25, "2": 25, "3": 25, "4": 0},
			want:         75,
			wantRequests: []string{"1/1", "25/1", "25/2", "25/3", "25/4"},
		},
		{
			name:           "result_info absent entirely",
			omitResultInfo: true,
			counts:         map[string]int{"1": 3},
			want:           3,
			wantRequests:   []string{"1/1", "25/1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var seq atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				perPage, page := q.Get("per_page"), q.Get("page")
				got := perPage + "/" + page
				i := int(seq.Add(1)) - 1
				if i >= len(tt.wantRequests) {
					t.Errorf("unexpected extra request %q", got)
				} else if tt.wantRequests[i] != got {
					t.Errorf("request %d = %q, want %q", i, got, tt.wantRequests[i])
				}

				if perPage == "1" {
					if tt.omitResultInfo {
						fmt.Fprintf(w, `{"success":true,"errors":[],"result":%s}`, resultJSON(1))
						return
					}
					writeOK(w, 1, 1, 1, nil) // result_info without total_count
					return
				}
				n, ok := tt.counts[page]
				if !ok {
					t.Errorf("unexpected page %q", page)
				}
				p, err := strconv.Atoi(page)
				if err != nil {
					t.Errorf("non-numeric page %q", page)
				}
				writeOK(w, p, 25, n, nil)
			}))
			defer srv.Close()

			builds, err := New(srv.URL, testAccount, testProject, testToken).Builds(context.Background())
			if err != nil {
				t.Fatalf("Builds: %v", err)
			}
			if builds == nil || *builds != tt.want {
				t.Fatalf("Builds = %v, want %d", builds, tt.want)
			}
			if got := int(seq.Load()); got != len(tt.wantRequests) {
				t.Errorf("requests = %d, want %d", got, len(tt.wantRequests))
			}
		})
	}
}

func TestBuildsDisabled(t *testing.T) {
	tests := []struct {
		name                             string
		baseURL, account, project, token string
	}{
		{"no base", "", testAccount, testProject, testToken},
		{"no account", "http://127.0.0.1:1", "", testProject, testToken},
		{"no project", "http://127.0.0.1:1", testAccount, "", testToken},
		{"no token", "http://127.0.0.1:1", testAccount, testProject, ""},
		{"all empty", "", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			builds, err := New(tt.baseURL, tt.account, tt.project, tt.token).Builds(context.Background())
			if err != nil {
				t.Fatalf("Builds: %v", err)
			}
			if builds != nil {
				t.Errorf("Builds = %v, want nil for disabled source", builds)
			}
		})
	}
}

func TestBuildsStatusErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantMsg string
	}{
		{"unauthorized", http.StatusUnauthorized, "auth failed"},
		{"forbidden", http.StatusForbidden, "auth failed"},
		{"not found", http.StatusNotFound, "not found"},
		{"rate limited", http.StatusTooManyRequests, "rate limited"},
		{"server error", http.StatusInternalServerError, "upstream failure"},
		{"unavailable", http.StatusServiceUnavailable, "upstream failure"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "nope", tt.status)
			}))
			defer srv.Close()

			builds, err := New(srv.URL, testAccount, testProject, testToken).Builds(context.Background())
			if err == nil {
				t.Fatalf("Builds = %v, want error", builds)
			}
			if builds != nil {
				t.Errorf("Builds = %v, want nil on error", builds)
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantMsg)
			}
		})
	}
}

func TestBuildsMalformedJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":true,"result_info":`))
	}))
	defer srv.Close()

	builds, err := New(srv.URL, testAccount, testProject, testToken).Builds(context.Background())
	if err == nil {
		t.Fatalf("Builds = %v, want decode error", builds)
	}
	if !strings.Contains(err.Error(), "decoding response") {
		t.Errorf("error = %q, want it to mention decoding", err)
	}
}

func TestBuildsAPIError(t *testing.T) {
	t.Run("with errors", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"success":false,"errors":[{"code":8000007,"message":"Project not found."}]}`))
		}))
		defer srv.Close()

		builds, err := New(srv.URL, testAccount, testProject, testToken).Builds(context.Background())
		if err == nil {
			t.Fatalf("Builds = %v, want error", builds)
		}
		if !strings.Contains(err.Error(), "8000007") || !strings.Contains(err.Error(), "Project not found.") {
			t.Errorf("error = %q, want code and message from the envelope", err)
		}
	})

	t.Run("empty errors does not panic", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"success":false,"errors":[]}`))
		}))
		defer srv.Close()

		builds, err := New(srv.URL, testAccount, testProject, testToken).Builds(context.Background())
		if err == nil {
			t.Fatalf("Builds = %v, want error", builds)
		}
		if !strings.Contains(err.Error(), "no errors") {
			t.Errorf("error = %q, want the empty-errors fallback", err)
		}
	})
}

func TestCollect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeOK(w, 1, 1, 1, ptrInt(16))
	}))
	defer srv.Close()

	stats, err := New(srv.URL, testAccount, testProject, testToken).Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if stats.Builds == nil || *stats.Builds != 16 {
		t.Fatalf("Collect = %+v, want builds 16", stats)
	}
}

func TestCollectFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	stats, err := New(srv.URL, testAccount, testProject, testToken).Collect(context.Background())
	if err == nil {
		t.Fatal("Collect = nil error, want failure")
	}
	if stats.Builds != nil {
		t.Errorf("Collect = %+v, want nil builds", stats)
	}
}
