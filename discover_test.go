package main

import (
	"errors"
	"testing"

	"github.com/aws/smithy-go"
)

func TestFindHostname(t *testing.T) {
	tests := []struct {
		names []string
		want  string
		err   error
	}{
		{[]string{"/amazin-object-storage-node-1"}, "amazin-object-storage-node-1", nil},
		{[]string{"/other", "/amazin-object-storage-node-2"}, "amazin-object-storage-node-2", nil},
		{[]string{"/other"}, "", errNoHostname},
	}
	for _, tt := range tests {
		got, err := findHostname(tt.names)
		if !errors.Is(err, tt.err) || got != tt.want {
			t.Errorf("findHostname(%v) = %q, %v; want %q, %v", tt.names, got, err, tt.want, tt.err)
		}
	}
}

func TestErrorPredicates(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		notFound bool
		exists   bool
	}{
		{"no such key", &smithy.GenericAPIError{Code: "NoSuchKey"}, true, false},
		{"not found", &smithy.GenericAPIError{Code: "NotFound"}, true, false},
		{"bucket exists", &smithy.GenericAPIError{Code: "BucketAlreadyOwnedByYou"}, false, true},
		{"other", &smithy.GenericAPIError{Code: "AccessDenied"}, false, false},
		{"nil", nil, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isNotFound(tt.err); got != tt.notFound {
				t.Errorf("isNotFound = %v, want %v", got, tt.notFound)
			}
			if got := isBucketExists(tt.err); got != tt.exists {
				t.Errorf("isBucketExists = %v, want %v", got, tt.exists)
			}
		})
	}
}
