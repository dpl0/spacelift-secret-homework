package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

const bucketName = "objects"

var errNoNodes = errors.New("no storage nodes available")

func pickServer(object string, nodes NodeMap) (NodeAccessInfo, error) {
	if len(nodes) == 0 {
		return NodeAccessInfo{}, errNoNodes
	}

	var winner string
	highest := uint64(0)

	for k := range nodes {
		sum := sha256.Sum256([]byte(k + "/" + object))
		score := binary.BigEndian.Uint64(sum[:8])

		if score > highest || (score == highest && k > winner) {
			highest = score
			winner = k
		}
	}

	return nodes[winner], nil
}

// Makes sure every rustfs instance has a `bucketName` bucket to store objects.
func ensureBucket(ctx context.Context, nodes NodeMap) error {
	const (
		bucketMinBackoff = 500 * time.Millisecond
		bucketMaxBackoff = 5 * time.Second
	)

	pending := make(NodeMap, len(nodes))
	for name, node := range nodes {
		pending[name] = node
	}

	backoff := bucketMinBackoff
	failed := make(map[string]bool)

	for len(pending) > 0 {
		for name, node := range pending {
			_, err := node.Client.HeadBucket(ctx, &s3.HeadBucketInput{
				Bucket: aws.String(bucketName),
			})
			if err != nil {
				_, err = node.Client.CreateBucket(ctx, &s3.CreateBucketInput{
					Bucket: aws.String(bucketName),
				})
			}
			if err == nil || isBucketExists(err) {
				log.Printf("bucket ready on %s", name)
				delete(pending, name)
				delete(failed, name)
				continue
			}
			if !failed[name] {
				log.Printf("creating bucket on %s: %v (retrying)", name, err)
				failed[name] = true
			}
		}

		if len(pending) == 0 {
			break
		}

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff = min(backoff*2, bucketMaxBackoff)
	}
	return nil
}

func isBucketExists(err error) bool {
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	code := apiErr.ErrorCode()
	return code == "BucketAlreadyOwnedByYou" || code == "BucketAlreadyExists"
}

func isNotFound(err error) bool {
	var notFound *types.NoSuchKey
	if errors.As(err, &notFound) {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode() == "NoSuchKey" || apiErr.ErrorCode() == "NotFound"
	}
	return false
}

// Checks for valid IDs:
//   - ASCII
//   - 32 characters maximum.
//   - only alphanumeric ids
func isValidID(id string) bool {
	if len(id) == 0 || len(id) > 32 {
		return false
	}
	for _, c := range id {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

type gateway struct {
	nodes NodeMap
}

func logRequest(r *http.Request, object, node string, status int, start time.Time, err error) {
	elapsed := time.Since(start).Round(time.Millisecond)
	if err != nil {
		log.Printf("%s %s node=%s status=%d request_bytes=%d duration=%s error=%v", r.Method, object, node, status, r.ContentLength, elapsed, err)
		return
	}
	log.Printf("%s %s node=%s status=%d request_bytes=%d duration=%s", r.Method, object, node, status, r.ContentLength, elapsed)
}

func (g *gateway) get(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	nodeName := "-"
	object := r.PathValue("id")
	if !isValidID(object) {
		http.Error(w, "invalid object id", http.StatusBadRequest)
		logRequest(r, object, nodeName, http.StatusBadRequest, start, nil)
		return
	}

	node, err := pickServer(object, g.nodes)
	if err != nil {
		http.Error(w, "no storage nodes available", http.StatusServiceUnavailable)
		logRequest(r, object, nodeName, http.StatusServiceUnavailable, start, err)
		return
	}
	nodeName = node.Node

	out, err := node.Client.GetObject(r.Context(), &s3.GetObjectInput{
		Bucket: aws.String(bucketName),
		Key:    aws.String(object),
	})
	if err != nil {
		if isNotFound(err) {
			http.NotFound(w, r)
			logRequest(r, object, nodeName, http.StatusNotFound, start, nil)
			return
		}
		http.Error(w, "failed to fetch object", http.StatusBadGateway)
		logRequest(r, object, nodeName, http.StatusBadGateway, start, err)
		return
	}
	defer out.Body.Close()

	if out.ContentType != nil {
		w.Header().Set("Content-Type", *out.ContentType)
	}
	_, copyErr := io.Copy(w, out.Body)
	logRequest(r, object, nodeName, http.StatusOK, start, copyErr)
}

func (g *gateway) put(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	nodeName := "-"
	object := r.PathValue("id")
	if !isValidID(object) {
		http.Error(w, "invalid object id", http.StatusBadRequest)
		logRequest(r, object, nodeName, http.StatusBadRequest, start, nil)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "failed to read body", http.StatusBadRequest)
		logRequest(r, object, nodeName, http.StatusBadRequest, start, err)
		return
	}

	node, err := pickServer(object, g.nodes)
	if err != nil {
		http.Error(w, "no storage nodes available", http.StatusServiceUnavailable)
		logRequest(r, object, nodeName, http.StatusServiceUnavailable, start, err)
		return
	}
	nodeName = node.Node

	_, err = node.Client.PutObject(r.Context(), &s3.PutObjectInput{
		Bucket:        aws.String(bucketName),
		Key:           aws.String(object),
		Body:          bytes.NewReader(body),
		ContentLength: aws.Int64(int64(len(body))),
	})
	if err != nil {
		http.Error(w, "failed to store object", http.StatusBadGateway)
		logRequest(r, object, nodeName, http.StatusBadGateway, start, err)
		return
	}

	w.WriteHeader(http.StatusOK)
	logRequest(r, object, nodeName, http.StatusOK, start, nil)
}
