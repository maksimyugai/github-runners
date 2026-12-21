// Command dns-probe compares Go's configured resolver with each runner DNS
// server. Run the same binary on the host and inside a disposable runner.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const name = "proxy.golang.org."

func direct(server string) *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, net.JoinHostPort(server, "53"))
	}}
}

type lookup func(context.Context, string, string) ([]net.IP, error)

func probe(ctx context.Context, resolve lookup) error {
	ips, err := resolve(ctx, "ip", name)
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return fmt.Errorf("empty DNS answer")
	}
	return nil
}

func main() {
	rounds := flag.Int("rounds", 20, "number of rounds, one per second unless DNS is slow")
	flag.Parse()
	if *rounds < 1 || *rounds > 300 || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: dns-probe [-rounds 1..300]")
		os.Exit(2)
	}
	resolvers := map[string]*net.Resolver{"default": {PreferGo: true}, "1.1.1.1": direct("1.1.1.1"), "8.8.8.8": direct("8.8.8.8")}
	var wg sync.WaitGroup
	var failed atomic.Bool
	for server, r := range resolvers {
		wg.Go(func() {
			failures := 0
			for i := 1; i <= *rounds; i++ {
				start := time.Now()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				err := probe(ctx, r.LookupIP)
				cancel()
				elapsed := time.Since(start)
				if err != nil {
					failures++
				}
				fmt.Printf("%s server=%s round=%d ms=%d err=%v\n", start.UTC().Format(time.RFC3339Nano), server, i, elapsed.Milliseconds(), err)
				if i < *rounds {
					time.Sleep(time.Second - elapsed)
				}
			}
			fmt.Printf("server=%s failures=%d/%d\n", server, failures, *rounds)
			if failures > 0 {
				failed.Store(true)
			}
		})
	}
	wg.Wait()
	if failed.Load() {
		os.Exit(1)
	}
}
