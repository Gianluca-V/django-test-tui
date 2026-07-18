package main

import (
	"path/filepath"
	"testing"
)

func TestOpenHistoryStore_CreatesUsableStoreUnderGivenDir(t *testing.T) {
	dir := t.TempDir()

	store, err := openHistoryStore(dir, filepath.Join(dir, "config"))
	if err != nil {
		t.Fatalf("openHistoryStore() error = %v", err)
	}
	defer store.Close()

	if _, err := store.ListRuns(); err != nil {
		t.Fatalf("ListRuns() on the opened store error = %v", err)
	}
}
