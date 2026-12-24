package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		slog.Error("SandStack failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	config, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	handler, err := server.New(config)
	if err != nil {
		return err
	}

	address := os.Getenv("SANDSTACK_LISTEN_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}

	httpServer := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	stopped := make(chan error, 1)
	go func() { stopped <- httpServer.Serve(listener) }()
	slog.Info("SandStack listening", "address", listener.Addr().String())

	select {
	case err := <-stopped:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpServer.Shutdown(shutdown)
	}
}

func loadConfig(getenv func(string) string) (server.Config, error) {
	config := server.Config{
		Username:      getenv("SANDSTACK_USERNAME"),
		Password:      getenv("SANDSTACK_PASSWORD"),
		ProjectName:   getenv("SANDSTACK_PROJECT"),
		AdminToken:    getenv("SANDSTACK_ADMIN_TOKEN"),
		AdminPassword: getenv("SANDSTACK_ADMIN_PASSWORD"),
		PublicURL:     getenv("SANDSTACK_PUBLIC_URL"),
	}
	const completeVariable = "SANDSTACK_COMPLETE_VOLUME_OPERATIONS"
	if value := getenv(completeVariable); value != "" {
		complete, err := strconv.ParseBool(value)
		if err != nil {
			return server.Config{}, fmt.Errorf("%s must be a boolean such as true or false, not %q", completeVariable, value)
		}
		config.CompleteVolumeOperations = complete
	}
	const dnsVariable = "SANDSTACK_DNS"
	if value := getenv(dnsVariable); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return server.Config{}, fmt.Errorf("%s must be a boolean such as true or false, not %q", dnsVariable, value)
		}
		config.DNS = enabled
	}
	const bareMetalVariable = "SANDSTACK_BAREMETAL"
	if value := getenv(bareMetalVariable); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return server.Config{}, fmt.Errorf("%s must be a boolean such as true or false, not %q", bareMetalVariable, value)
		}
		config.BareMetal = enabled
	}
	const loadBalancerVariable = "SANDSTACK_LOAD_BALANCER"
	if value := getenv(loadBalancerVariable); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return server.Config{}, fmt.Errorf(
				"%s must be a boolean such as true or false, not %q", loadBalancerVariable, value)
		}
		config.LoadBalancer = enabled
	}
	const reclaimVariable = "SANDSTACK_RECLAIM_INSTANCE_INTERVAL"
	if value := getenv(reclaimVariable); value != "" {
		seconds, err := strconv.ParseUint(value, 10, 31)
		if err != nil {
			return server.Config{}, fmt.Errorf("%s must be a whole number of seconds from 0, not %q", reclaimVariable, value)
		}
		config.ReclaimInstanceInterval = time.Duration(seconds) * time.Second
	}
	const keyManagerVariable = "SANDSTACK_KEY_MANAGER"
	if value := getenv(keyManagerVariable); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return server.Config{}, fmt.Errorf("%s must be a boolean such as true or false, not %q", keyManagerVariable, value)
		}
		config.KeyManager = enabled
	}
	const placementVariable = "SANDSTACK_PLACEMENT"
	if value := getenv(placementVariable); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return server.Config{}, fmt.Errorf("%s must be a boolean such as true or false, not %q", placementVariable, value)
		}
		config.Placement = enabled
	}
	return config, nil
}
