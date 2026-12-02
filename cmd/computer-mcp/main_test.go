package main

import (
	"reflect"
	"testing"
)

func TestCleanList(t *testing.T) {
	got := cleanList([]string{"a", " ", "b"})
	want := []string{"a", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cleanList = %v, want %v", got, want)
	}
}

func TestIsLoopback(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:8765": true,
		"[::1]:8765":     true,
		"localhost:8765": true,
		":8765":          false,
		"0.0.0.0:8765":   false,
		"[::]:8765":      false,
		"example.com:80": false,
	}

	for address, want := range cases {
		if got := isLoopback(address); got != want {
			t.Fatalf("isLoopback(%q) = %v, want %v", address, got, want)
		}
	}
}
