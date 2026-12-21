package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// networkOrphanAge protects the network of a runner whose container is about to
// be created.
const networkOrphanAge = "10m"

// createNetwork gives a runner a bridge of its own. A Linux bridge takes its MAC
// address from its members, so on a shared bridge, one runner's exit changes the
// gateway's address and cuts off the others until their ARP entries expire.
//
// Podman's own API is tried first. Through the Docker API, Podman puts a DNS
// proxy on the network, which replaces the resolvers that options sets.
func (e *Engine) createNetwork(ctx context.Context, name string) error {
	labels := map[string]string{labelManagedBy: managedBy}
	body, err := json.Marshal(map[string]any{
		"name": name, "driver": "bridge", "dns_enabled": false, "labels": labels,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://engine/v4.0.0/libpod/networks/create", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	dial := e.api.Dialer()
	podman := http.Client{Transport: &http.Transport{
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		DisableKeepAlives: true,
	}}
	resp, err := podman.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated:
		return nil
	case http.StatusNotFound: // Docker does not have this API.
		_, err := e.api.NetworkCreate(ctx, name, client.NetworkCreateOptions{Driver: "bridge", Labels: labels})
		return err
	}
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return fmt.Errorf("%s: %s", resp.Status, bytes.TrimSpace(message))
}

// removeNetwork deletes a runner's network, and those that an interrupted start
// or removal left behind.
func (e *Engine) removeNetwork(ctx context.Context, name string) error {
	_, err := e.api.NetworkRemove(ctx, name, client.NetworkRemoveOptions{})
	// The next removal tries again. Networks with a container are not affected.
	_, _ = e.api.NetworkPrune(ctx, client.NetworkPruneOptions{
		Filters: client.Filters{}.Add("label", labelManagedBy+"="+managedBy).Add("until", networkOrphanAge),
	})
	if err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("remove network %s: %w", name, err)
	}
	return nil
}
