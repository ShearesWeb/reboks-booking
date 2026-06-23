package auth

import (
	"context"
	"testing"
	"time"
)

func TestLoginSignatureAndFastFail(t *testing.T) {
	// Pre-cancelled context: Login must return an error quickly and never panic.
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
	defer cancel()
	time.Sleep(2 * time.Millisecond)
	_, err := Login(ctx, "https://reboks.nus.edu.sg/nus_public_web/public/index.php", "u", "p")
	if err == nil {
		t.Fatal("expected error for cancelled context")
	}
}

func TestContainsURL(t *testing.T) {
	tests := []struct {
		loc  string
		sub  string
		want bool
	}{
		{"https://vafs.u.nus.edu/login", "vafs.u.nus.edu", true},
		{"https://reboks.nus.edu.sg/home", "/home", true},
		{"https://reboks.nus.edu.sg/index", "/home", false},
		{"", "vafs", false},
		{"vafs", "", true},
	}
	for _, tc := range tests {
		got := containsURL(tc.loc, tc.sub)
		if got != tc.want {
			t.Errorf("containsURL(%q, %q) = %v, want %v", tc.loc, tc.sub, got, tc.want)
		}
	}
}
