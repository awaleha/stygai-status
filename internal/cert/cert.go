package cert

import (
	"context"
	"crypto/tls"
	"fmt"
	"time"
)

// Days returns the leaf certificate's remaining lifetime in whole days,
// truncated toward zero. A negative value means the certificate expired at
// least a day ago; 0 covers the boundary day in either direction. A dial or
// handshake failure returns nil and an error.
func Days(ctx context.Context, addr, serverName string) (*int, error) {
	dialer := tls.Dialer{
		Config: &tls.Config{
			ServerName:         serverName,
			InsecureSkipVerify: true, // deliberate: expired certificates must remain readable
		},
	}
	tlsCon, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("cert %s: %w", addr, err)
	}
	defer tlsCon.Close()
	leaf := tlsCon.(*tls.Conn).ConnectionState().PeerCertificates[0]
	days := daysUntil(leaf.NotAfter, time.Now())
	return &days, nil
}

func daysUntil(notAfter, now time.Time) int {
	// Truncated toward zero: 0 is the boundary day, expiring within the
	// next 24 hours or expired within the last 24 hours.
	return int(notAfter.Sub(now) / (24 * time.Hour))
}

func DaysFor(addr, serverName string) func(context.Context) (*int, error) {
	if addr == "" || serverName == "" {
		return func(context.Context) (*int, error) { return nil, nil }
	}
	return func(ctx context.Context) (*int, error) {
		return Days(ctx, addr, serverName)
	}
}
