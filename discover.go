package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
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

func getNodeInfo(ctx context.Context, apiClient client.APIClient, ctr container.Summary) (hostname string, info NodeAccessInfo, err error) {
	hostname, err = findHostname(ctr.Names)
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

	creds := credentials.NewStaticCredentialsProvider(accessKey, secretKey, "")
	// Since we have everything, we can make a cached s3Client now!
	s3Client := newS3Client(ip, creds)

	info = NodeAccessInfo{IP: ip, Node: hostname, Credentials: creds, Client: s3Client}
	return hostname, info, nil
}

func newS3Client(ip netip.Addr, credentials aws.CredentialsProvider) *s3.Client {
	config := aws.Config{
		Region:      "us-east-1", // we just need a valid one
		Credentials: credentials,
	}
	endpoint := aws.String("http://" + net.JoinHostPort(ip.String(), "9000"))
	return s3.NewFromConfig(config, func(o *s3.Options) {
		o.BaseEndpoint = endpoint
		o.UsePathStyle = true
	})
}

func scanNetwork(ctx context.Context, apiClient client.APIClient) (NodeMap, error) {
	result := make(NodeMap)

	containers, err := apiClient.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: client.Filters{}.Add("name", hostnamePrefix),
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
	// Client reused through different scans.
	apiClient, err := client.New(client.FromEnv)
	if err != nil {
		return nil, err
	}
	defer apiClient.Close()

	for {
		attemptCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		hosts, err := scanNetwork(attemptCtx, apiClient)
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
