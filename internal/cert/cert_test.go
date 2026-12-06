package cert

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDaysUntil(t *testing.T) {
	now := time.Date(2026, time.December, 6, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		notAfter time.Time
		want     int
	}{
		{"thirty days ahead", now.Add(30 * 24 * time.Hour), 30},
		{"three days expired", now.Add(-3 * 24 * time.Hour), -3},
		{"under a day ahead", now.Add(12 * time.Hour), 0},
		// Truncation: a recent expiry still lands on the boundary day.
		// Change this to -1 if daysUntil switches to math.Floor.
		{"under a day expired", now.Add(-12 * time.Hour), 0},
		{"exactly one day ahead", now.Add(24 * time.Hour), 1},
		{"exactly one day expired", now.Add(-24 * time.Hour), -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := daysUntil(tt.notAfter, now); got != tt.want {
				t.Errorf("daysUntil(%v, %v) = %d, want %d", tt.notAfter, now, got, tt.want)
			}
		})
	}
}

func TestDays(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	before := time.Now()
	got, err := Days(context.Background(), srv.Listener.Addr().String(), "example.com")
	after := time.Now()
	if err != nil {
		t.Fatalf("Days: %v", err)
	}
	if got == nil {
		t.Fatal("Days = nil, want a day count")
	}

	low := daysUntil(srv.Certificate().NotAfter, after)
	high := daysUntil(srv.Certificate().NotAfter, before)
	if *got < low || *got > high {
		t.Errorf("Days = %d, want between %d and %d", *got, low, high)
	}
}

func TestDaysDialFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	got, err := Days(context.Background(), addr, "example.com")
	if err == nil {
		t.Fatal("Days = nil error, want a dial failure")
	}
	if got != nil {
		t.Errorf("Days = %v, want nil", got)
	}
}
