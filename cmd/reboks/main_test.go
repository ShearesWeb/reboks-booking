package main

import (
	"testing"
)

func TestParseCatalogFlags_Defaults(t *testing.T) {
	out, err := parseCatalogFlags(nil)
	if err != nil {
		t.Fatalf("parseCatalogFlags: %v", err)
	}
	if out.outPath != "config/reboks-catalog.json" {
		t.Fatalf("outPath = %q, want config/reboks-catalog.json", out.outPath)
	}
}

func TestParseCatalogFlags_Override(t *testing.T) {
	out, err := parseCatalogFlags([]string{"--out", "/tmp/cat.json"})
	if err != nil {
		t.Fatalf("parseCatalogFlags: %v", err)
	}
	if out.outPath != "/tmp/cat.json" {
		t.Fatalf("outPath = %q, want /tmp/cat.json", out.outPath)
	}
}
