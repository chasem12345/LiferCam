package main

// -health: asks the page of a running LiferCam on this machine whether it
// answers, for Docker's health check. It reads no settings and no models.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// healthAddress is where the running program's page is asked: the -listen
// value, with "every address" turned into this machine itself.
func healthAddress(listen string) string {
	if listen == "" {
		listen = "127.0.0.1:8090"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// health says nil when the page at address answers its status within 5 s.
func health(ctx context.Context, address string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/status.json", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("the page at %s did not answer: %w", address, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the page at %s answered %d", address, resp.StatusCode)
	}
	return nil
}
