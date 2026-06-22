package main

import (
	"flag"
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

func TestParseReconcileFlags(t *testing.T) {
	def, err := parseReconcileFlags(nil)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if def.apply {
		t.Fatalf("apply default = true, want false")
	}
	if def.catalogPath != "config/reboks-catalog.json" {
		t.Fatalf("catalogPath = %q", def.catalogPath)
	}

	on, err := parseReconcileFlags([]string{"--apply"})
	if err != nil {
		t.Fatalf("parse --apply: %v", err)
	}
	if !on.apply {
		t.Fatalf("apply = false after --apply")
	}
}

func TestSeedSchedulesDefaultFile(t *testing.T) {
	fs := flag.NewFlagSet("seed-schedules", flag.ContinueOnError)
	file := fs.String("file", "config/bookings.yaml", "path to bookings.yaml")
	if err := fs.Parse([]string{}); err != nil {
		t.Fatal(err)
	}
	if *file != "config/bookings.yaml" {
		t.Errorf("default file = %q, want config/bookings.yaml", *file)
	}
	if err := fs.Parse([]string{"--file", "/tmp/x.yaml"}); err != nil {
		t.Fatal(err)
	}
	if *file != "/tmp/x.yaml" {
		t.Errorf("override file = %q", *file)
	}
}
