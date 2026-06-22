package db

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// dockerAvailable reports whether the docker CLI + daemon are usable.
func dockerAvailable() bool {
	return exec.Command("docker", "info").Run() == nil
}

// testStore starts a throwaway postgres:16-alpine container, waits for it to
// accept connections, applies SchemaDDLForTests, and returns a Store wired to it.
// The container and pool are torn down via t.Cleanup.
func testStore(t *testing.T) *Store {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping DB test in -short mode")
	}
	if !dockerAvailable() {
		t.Skip("docker not available")
	}

	const (
		pw   = "test"
		dbnm = "reboks_test"
	)
	// Random host port; let docker pick by publishing container 5432 to an
	// ephemeral host port, then read it back.
	name := fmt.Sprintf("reboks-pg-%d", time.Now().UnixNano())
	runOut, err := exec.Command("docker", "run", "-d", "--name", name,
		"-e", "POSTGRES_PASSWORD="+pw,
		"-e", "POSTGRES_DB="+dbnm,
		"-P", "postgres:16-alpine").CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %v\n%s", err, runOut)
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", name).Run()
	})

	// The port mapping may not be registered the instant `docker run -d`
	// returns on a cold/slow daemon, so retry until we get a non-empty
	// host:port before building the DSN.
	var hostPort string
	for try := 0; try < 10; try++ {
		portOut, perr := exec.Command("docker", "port", name, "5432/tcp").Output()
		if perr == nil {
			// e.g. "0.0.0.0:49153\n[::]:49153\n" -> port after the last colon of line 1.
			line := strings.SplitN(strings.TrimSpace(string(portOut)), "\n", 2)[0]
			if i := strings.LastIndex(line, ":"); i >= 0 {
				if p := line[i+1:]; p != "" {
					hostPort = p
					break
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	if hostPort == "" {
		t.Fatalf("docker port: no host port mapping for %s after retries", name)
	}
	dsn := fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%s/%s?sslmode=disable", pw, hostPort, dbnm)

	ctx := context.Background()
	// Wait up to 30s for the server to accept connections, then build the
	// Store via the real New() constructor so its DSN-parse/Ping path is tested.
	deadline := time.Now().Add(30 * time.Second)
	var s *Store
	for {
		s, err = New(ctx, dsn)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("postgres not ready: %v", err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Cleanup(s.Close)
	if _, err := s.pool.Exec(ctx, SchemaDDLForTests); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return s
}
