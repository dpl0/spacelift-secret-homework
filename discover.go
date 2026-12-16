package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const hostnamePrefix string = "amazin-object-storage-node"

var errNoHostname = errors.New("hostname prefix not found")
var errNoNetworks = errors.New("no networks for host")
var errInvalidIP = errors.New("invalid host IP")
var errNoConfig = errors.New("empty container config")
var errNoCredentials = errors.New("no RustFS credentials")

func findHostname(names []string) (string, error) {
	for _, s := range names {
		if strings.Contains(s, hostnamePrefix) {
			trimmed := strings.TrimPrefix(s, "/")
			return trimmed, nil
		}
	}
	return "", errNoHostname
}

func getNodeInfo(ctx context.Context, apiClient *client.Client, ctr container.Summary) (string, NodeAccessInfo, error) {
	info := NodeAccessInfo{}
	hostname, err := findHostname(ctr.Names)
	if err != nil {
		return "", info, err
	}

	var ip netip.Addr
	if ctr.NetworkSettings == nil {
		return "", info, errNoNetworks

	}
	for netName, ep := range ctr.NetworkSettings.Networks {
		if ep != nil && strings.Contains(netName, "amazin-object-storage") {
			ip = ep.IPAddress
			break
		}
	}
	if !ip.IsValid() {
		return "", info, errInvalidIP
	}

	// RustFS access keys
	var accessKey, secretKey string
	res, err := apiClient.ContainerInspect(ctx, ctr.ID, client.ContainerInspectOptions{})
	if err != nil {
		return "", info, fmt.Errorf("inspect %s: %w", ctr.ID, err)
	}

	if res.Container.Config == nil {
		return "", info, errNoConfig
	}
	for _, kv := range res.Container.Config.Env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch k {
		case "RUSTFS_ACCESS_KEY":
			accessKey = v
		case "RUSTFS_SECRET_KEY":
			secretKey = v
		}
	}
	if accessKey == "" || secretKey == "" {
		return "", info, errNoCredentials
	}

	info = NodeAccessInfo{IP: ip, AccessKey: accessKey, SecretKey: secretKey}
	return hostname, info, nil
}

func scanNetwork(ctx context.Context) (NodeMap, error) {
	result := make(NodeMap)

	apiClient, err := client.New(client.FromEnv)
	if err != nil {
		return nil, err
	}
	defer apiClient.Close()

	containers, err := apiClient.ContainerList(ctx, client.ContainerListOptions{
		Filters: client.Filters{}.Add("name", hostnamePrefix).Add("status", "running"),
	})
	if err != nil {
		return nil, err
	}

	// Print each container's ID, status and the image it was created from.
	for _, ctr := range containers.Items {
		hostname, info, err := getNodeInfo(ctx, apiClient, ctr)
		if err != nil {
			log.Printf("skipping container %s: %v", ctr.ID, err)
			continue
		}
		result[hostname] = info
	}
	return result, nil
}

func discover(ctx context.Context) (NodeMap, error) {
	const (
		attemptTimeout = 10 * time.Second
		minBackoff     = 500 * time.Millisecond
		maxBackoff     = 5 * time.Second
	)

	backoff := minBackoff
	for {
		attemptCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		hosts, err := scanNetwork(attemptCtx)
		cancel() // not defered, in a loop it would only run on return

		switch {
		case err == nil && len(hosts) > 0:
			return hosts, nil
		case err != nil:
			log.Printf("scanning docker: %v (retrying in %s)", err, backoff)
		default:
			log.Printf("no storage nodes running yet (retrying in %s)", backoff)
		}

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		backoff = min(backoff*2, maxBackoff)
	}
}
