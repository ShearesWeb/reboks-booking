package db

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// dockerAvailable reports whether the docker CLI + daemon are usable.
func dockerAvailable() bool {
	return exec.Command("docker", "info").Run() == nil
}

// testStore starts a throwaway postgres:16-alpine container, waits for it to
// accept connections, applies testSchemaDDL, and returns a Store wired to it.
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

	portOut, err := exec.Command("docker", "port", name, "5432/tcp").Output()
	if err != nil {
		t.Fatalf("docker port: %v", err)
	}
	// e.g. "0.0.0.0:49153\n[::]:49153\n" -> take the port after the last colon of line 1.
	line := strings.SplitN(strings.TrimSpace(string(portOut)), "\n", 2)[0]
	hostPort := line[strings.LastIndex(line, ":")+1:]
	dsn := fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%s/%s?sslmode=disable", pw, hostPort, dbnm)

	ctx := context.Background()
	// Wait up to 30s for the server to accept connections.
	deadline := time.Now().Add(30 * time.Second)
	var pool *pgxpool.Pool
	for {
		pool, err = pgxpool.New(ctx, dsn)
		if err == nil && pool.Ping(ctx) == nil {
			break
		}
		if pool != nil {
			pool.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("postgres not ready: %v", err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	if _, err := pool.Exec(ctx, testSchemaDDL); err != nil {
		pool.Close()
		t.Fatalf("apply schema: %v", err)
	}
	s := &Store{pool: pool}
	t.Cleanup(s.Close)
	return s
}
