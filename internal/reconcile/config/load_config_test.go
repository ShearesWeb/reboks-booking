package config

import "testing"

func TestBuildDSN(t *testing.T) {
	dsn := BuildDSN(DBConfig{Host: "h", Port: 5432, User: "u", Password: "p", DBName: "d"})
	want := "postgres://u:p@h:5432/d?sslmode=disable&search_path=public,internal,enum"
	if dsn != want {
		t.Fatalf("BuildDSN = %q, want %q", dsn, want)
	}
}
