package main

import (
	"context"
	"net"
	"testing"
)

func TestProbe(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ips     []net.IP
		err     error
		wantErr bool
	}{
		{"answer", []net.IP{net.IPv4(192, 0, 2, 1)}, nil, false},
		{"empty", nil, nil, true},
		{"timeout", nil, context.DeadlineExceeded, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := probe(t.Context(), func(ctx context.Context, network, host string) ([]net.IP, error) {
				if network != "ip" || host != "proxy.golang.org." {
					t.Fatalf("unexpected lookup %s %s", network, host)
				}
				return tc.ips, tc.err
			})
			if (err != nil) != tc.wantErr || tc.err != nil && err != tc.err {
				t.Fatalf("got %v", err)
			}
		})
	}
}
