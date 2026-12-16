package main

import (
	"errors"
	"hash/fnv"
	"io"
	"log"
	"net/http"
)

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

func get(w http.ResponseWriter, r *http.Request) {
	object := r.PathValue("id")
	server, err := pickServer(object, nodes)
	if err != nil {
		log.Printf("put() picking server: %w", err)
	}
	body, ok := objects[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	io.WriteString(w, body)
}

func put(w http.ResponseWriter, r *http.Request, nodes NodeMap) {
	// TODO: Make this streamed!
	body, _ := io.ReadAll(r.Body)
	object := r.PathValue("id")
	server, err := pickServer(object, nodes)
	if err != nil {
		log.Printf("put() picking server: %w", err)
	}
	// Reroute request to rustfs instance on port 9001

}
