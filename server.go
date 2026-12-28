package main

import (
	"bytes"
	"context"
	"errors"
	"hash/fnv"
	"io"
	"log"
	"net/http"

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

	for k, _ := range nodes {
		// FIXME: Remove log
		log.Println(k)
		ref := []byte(k + "/" + object)
		hasher := fnv.New64a()
		hasher.Write(ref)
		score := hasher.Sum64()

		// If collision, we don't depend on map iteration order.
		if score > highest || (score == highest && k > winner) {
			highest = score
			winner = k
			// FIXME: Remove this log
			log.Printf("calculated hash for %s: %d", ref, score)
		}
	}

	return nodes[winner], nil
}

func ensureBucket(ctx context.Context, nodes NodeMap) {
	for name, node := range nodes {
		_, err := node.Client.HeadBucket(ctx, &s3.HeadBucketInput{
			Bucket: aws.String(bucketName),
		})
		if err == nil {
			continue
		}

		_, err = node.Client.CreateBucket(ctx, &s3.CreateBucketInput{
			Bucket: aws.String(bucketName),
		})
		if err != nil && !isBucketExists(err) {
			log.Printf("creating bucket on %s: %v", name, err)
		}
	}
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

type gateway struct {
	nodes NodeMap
}

func (g *gateway) get(w http.ResponseWriter, r *http.Request) {
	object := r.PathValue("id")

	node, err := pickServer(object, g.nodes)
	if err != nil {
		http.Error(w, "no storage nodes available", http.StatusServiceUnavailable)
		return
	}

	out, err := node.Client.GetObject(r.Context(), &s3.GetObjectInput{
		Bucket: aws.String(bucketName),
		Key:    aws.String(object),
	})
	if err != nil {
		if isNotFound(err) {
			http.NotFound(w, r)
			return
		}
		log.Printf("get %s: %v", object, err)
		http.Error(w, "failed to fetch object", http.StatusBadGateway)
		return
	}
	defer out.Body.Close()

	if out.ContentType != nil {
		w.Header().Set("Content-Type", *out.ContentType)
	}
	if _, err := io.Copy(w, out.Body); err != nil {
		log.Printf("streaming %s: %v", object, err)
	}
}

func (g *gateway) put(w http.ResponseWriter, r *http.Request) {
	object := r.PathValue("id")

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}

	node, err := pickServer(object, g.nodes)
	if err != nil {
		http.Error(w, "no storage nodes available", http.StatusServiceUnavailable)
		return
	}

	_, err = node.Client.PutObject(r.Context(), &s3.PutObjectInput{
		Bucket:        aws.String(bucketName),
		Key:           aws.String(object),
		Body:          bytes.NewReader(body),
		ContentLength: aws.Int64(int64(len(body))),
	})
	if err != nil {
		log.Printf("put %s: %v", object, err)
		http.Error(w, "failed to store object", http.StatusBadGateway)
		return
	}

	w.WriteHeader(http.StatusOK)
}
