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

// Maps host name with node access information.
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

// # Milestones
// 1. Implement http server with REST api with GET/PUT (DONE)
// 2. Docker node discovery! (DONE)
// 3. Set up S3 clients for RustFS (DONE)
// 4. Proxy queries to the nodes when storing new objects, and updating hashmap.
//
// # Extra Effort milestones (nice to have)
// - Streaming objects as chunks (they might be too big).
// - Considering nodes going down or up (dynamic node membership).
// - Consider checking node healthz.
//
// # Possible errors
//   - Network timeouts
//   - Invalid network credentials
//   - Running out of disk/memory
//   - Gateway sta
//
// Important things from README:
// - You can assume that the set of RustFS instances doesn't change in a "test scenario", though you shouldn't assume any constant number of them existing.
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
