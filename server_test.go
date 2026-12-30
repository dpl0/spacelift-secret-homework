package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIsValidID(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{"a", true},
		{"Abc123", true},
		{strings.Repeat("a", 32), true},
		{"", false},
		{strings.Repeat("a", 33), false},
		{"a-b", false},
		{"é", false},
	}
	for _, tt := range tests {
		if got := isValidID(tt.id); got != tt.want {
			t.Errorf("isValidID(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}

func TestPickServer(t *testing.T) {
	nodes := func(n int) NodeMap {
		m := make(NodeMap, n)
		for i := range n {
			name := fmt.Sprintf("n%d", i)
			m[name] = NodeAccessInfo{Node: name}
		}
		return m
	}

	t.Run("empty", func(t *testing.T) {
		if _, err := pickServer("foo", nil); !errors.Is(err, errNoNodes) {
			t.Fatalf("got %v, want errNoNodes", err)
		}
	})

	t.Run("deterministic", func(t *testing.T) {
		ns := nodes(5)
		first, _ := pickServer("foo", ns)
		for range 20 {
			got, _ := pickServer("foo", ns)
			if got.Node != first.Node {
				t.Fatalf("got %s, want %s", got.Node, first.Node)
			}
		}
	})

	t.Run("spread", func(t *testing.T) {
		ns := nodes(4)
		hits := map[string]int{}
		for i := range 500 {
			n, _ := pickServer(fmt.Sprintf("id%d", i), ns)
			hits[n.Node]++
		}
		if len(hits) != len(ns) {
			t.Fatalf("used %d nodes, want %d", len(hits), len(ns))
		}
	})

	t.Run("minimal remap", func(t *testing.T) {
		all, without := nodes(4), nodes(4)
		delete(without, "n0")
		for i := range 500 {
			id := fmt.Sprintf("id%d", i)
			before, _ := pickServer(id, all)
			after, _ := pickServer(id, without)
			if before.Node != "n0" && before.Node != after.Node {
				t.Fatalf("%s moved from %s to %s", id, before.Node, after.Node)
			}
		}
	})
}

func TestHandlersRejectBadInput(t *testing.T) {
	g := &gateway{}
	tests := []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/object/bad-id", http.StatusBadRequest},
		{http.MethodPut, "/object/bad-id", http.StatusBadRequest},
		{http.MethodGet, "/object/ok", http.StatusServiceUnavailable},
		{http.MethodPut, "/object/ok", http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		req := httptest.NewRequest(tt.method, tt.path, strings.NewReader("x"))
		rec := httptest.NewRecorder()
		mux := http.NewServeMux()
		mux.HandleFunc("GET /object/{id}", g.get)
		mux.HandleFunc("PUT /object/{id}", g.put)
		mux.ServeHTTP(rec, req)
		if rec.Code != tt.want {
			t.Errorf("%s %s = %d, want %d", tt.method, tt.path, rec.Code, tt.want)
		}
	}
}
