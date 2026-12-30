package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type NodeAccessInfo struct {
	IP          netip.Addr
	Node        string
	Credentials credentials.StaticCredentialsProvider
	Client      *s3.Client
}

// NodeMap maps container name to its connection details.
type NodeMap map[string]NodeAccessInfo

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	hosts, err := discover(ctx)
	if err != nil {
		return fmt.Errorf("discovering storage nodes: %w", err)
	}

	for name, info := range hosts {
		log.Printf("node %s at %s", name, info.IP)
	}

	g := &gateway{nodes: hosts}
	if err := ensureBucket(ctx, hosts); err != nil {
		return fmt.Errorf("creating buckets: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /object/{id}", g.get)
	mux.HandleFunc("PUT /object/{id}", g.put)
	srv := &http.Server{
		Addr:              ":3000",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
