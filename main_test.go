package main

import (
	"os"
	"strings"
	"testing"
)

func TestEmbeddedVersionMatchesVersionFile(t *testing.T) {
	data, err := os.ReadFile("VERSION")
	if err != nil {
		t.Fatalf("read VERSION: %v", err)
	}
	want := strings.TrimSpace(string(data))
	if want == "" {
		t.Fatal("VERSION file is empty")
	}
	if got := strings.TrimSpace(canonicalVersion); got != want {
		t.Fatalf("embedded version = %q, want %q", got, want)
	}
}
