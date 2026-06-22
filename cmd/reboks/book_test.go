package main

import (
	"context"
	"strings"
	"testing"
)

func TestRunBook_parsesDryRunFlag(t *testing.T) {
	// No DB creds in the test env -> runBook must fail at config load, proving the
	// flag parse happened and we did not attempt auth/network first.
	t.Setenv("DB_PASSWORD", "")
	t.Setenv("PROJECT_REF", "")
	t.Setenv("DB_USER", "")
	t.Setenv("NUS_USERNAME", "")
	t.Setenv("NUS_PASSWORD", "")
	err := runBook(context.Background(), []string{"--dry-run"})
	if err == nil {
		t.Fatal("expected config/env error with empty environment")
	}
	// Must be an env/config failure, not a flag parse failure.
	if strings.Contains(err.Error(), "flag provided but not defined") {
		t.Fatalf("flag parse failed: %v", err)
	}
}

func TestRunBook_rejectsUnknownFlag(t *testing.T) {
	err := runBook(context.Background(), []string{"--nope"})
	if err == nil {
		t.Fatal("expected error for unknown flag")
	}
}
