package immich

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type requestInfo struct {
	method      string
	path        string
	contentType string
	key         string
	body        map[string]string
}

func TestPhotos(t *testing.T) {
	got := make(chan requestInfo, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := requestInfo{
			method:      r.Method,
			path:        r.URL.Path,
			contentType: r.Header.Get("Content-Type"),
			key:         r.Header.Get("X-Api-Key"),
		}
		if err := json.NewDecoder(r.Body).Decode(&info.body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		got <- info
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]int{"total": 12431})
	}))
	defer srv.Close()

	photos, err := New(srv.URL, "test-key").Photos(context.Background())
	if err != nil {
		t.Fatalf("Photos: %v", err)
	}
	if photos == nil || *photos != 12431 {
		t.Fatalf("Photos = %v, want 12431", photos)
	}

	info := <-got
	if info.method != http.MethodPost {
		t.Errorf("method = %q, want POST", info.method)
	}
	if info.path != "/api/search/statistics" {
		t.Errorf("path = %q, want /api/search/statistics", info.path)
	}
	if info.contentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", info.contentType)
	}
	if info.key != "test-key" {
		t.Errorf("X-Api-Key = %q, want test-key", info.key)
	}
	if info.body["type"] != "IMAGE" {
		t.Errorf("body = %v, want type IMAGE", info.body)
	}
}

func TestPhotosUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	photos, err := New(srv.URL, "bad-key").Photos(context.Background())
	if err == nil {
		t.Fatal("Photos = nil error, want failure")
	}
	if photos != nil {
		t.Errorf("Photos = %v, want nil", photos)
	}
}

func TestPhotosMalformedJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"total":`))
	}))
	defer srv.Close()

	photos, err := New(srv.URL, "key").Photos(context.Background())
	if err == nil {
		t.Fatal("Photos = nil error, want decode failure")
	}
	if photos != nil {
		t.Errorf("Photos = %v, want nil", photos)
	}
}

func TestPhotosDisabled(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		key     string
	}{
		{"no url", "", "key"},
		{"no key", "http://127.0.0.1:1", ""},
		{"neither", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			photos, err := New(tt.baseURL, tt.key).Photos(context.Background())
			if err != nil {
				t.Fatalf("Photos: %v", err)
			}
			if photos != nil {
				t.Errorf("Photos = %v, want nil", photos)
			}
		})
	}
}

func TestCollect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]int{"total": 12431})
	}))
	defer srv.Close()

	stats, err := New(srv.URL, "key").Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if stats.Photos == nil || *stats.Photos != 12431 {
		t.Fatalf("Collect = %+v, want photos 12431", stats)
	}
}

func TestCollectFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	stats, err := New(srv.URL, "key").Collect(context.Background())
	if err == nil {
		t.Fatal("Collect = nil error, want failure")
	}
	if stats.Photos != nil {
		t.Errorf("Collect = %+v, want nil photos", stats)
	}
}
