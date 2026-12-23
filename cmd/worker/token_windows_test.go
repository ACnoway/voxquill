package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSavedTokenIsBoundToDestination(t *testing.T) {
	dir := t.TempDir()
	s := settings{Server: "https://scheduler.invalid", Node: "test"}
	secret := []byte("test-only-worker-token")
	ciphertext, err := s.tokenData(secret, true)
	if err != nil || bytes.Contains(ciphertext, secret) {
		t.Fatalf("protect: %v", err)
	}
	s.Protected = ciphertext
	if err := s.save(dir); err != nil {
		t.Fatal(err)
	}
	s, err = loadSettings(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.tokenData(s.Protected, false); err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("unprotect: %v", err)
	}
	s.Server = "https://other.invalid"
	if _, err := s.tokenData(s.Protected, false); err == nil {
		t.Fatal("credential usable with another server")
	}
	s.Protected = nil
	if err := s.save(dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "worker.json"))
	if err != nil || bytes.Contains(data, []byte("token")) {
		t.Fatal("forgetting the credential did not remove it")
	}
}
