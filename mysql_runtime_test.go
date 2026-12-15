//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package queryman

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMySQLRuntimeFallback(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("HISTORY_FILE", filepath.Join(dir, "calls"))
	// No real VM or engine. Trace only the arguments needed by assertions.
	script := `#!/bin/sh
tool=${0##*/}
echo "$tool $1" >> "$HISTORY_FILE"
case "$tool $1" in
 "limactl list") echo "default Stopped";;
 "colima list") echo '{"name":"default","status":"Stopped","runtime":"docker"}';;
 "limactl stop"|"colima stop") exit 1;;
 "limactl start"|"colima start"|"podman info") exit 1;;
 "docker ps") [ "$4" = "label=io.queryman.test.owner=test" ] || exit 2; echo deadbeef;;
 "docker run") echo "$5 $7 $9" >> "$HISTORY_FILE"; exit 1;;
 "docker rm") echo "$4" >> "$HISTORY_FILE";;
esac
`
	for _, tool := range []string{"limactl", "colima", "podman", "docker"} {
		if err := os.WriteFile(filepath.Join(dir, tool), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LIMA_INSTANCE", "default")
	reply, cleanup, err := tryMySQL(t.Context(), "test", mysqlRuntimes())
	if err != nil || cleanup != nil || reply.Failure == "" {
		t.Fatalf("expected unavailable runtimes, got %v, %v", reply, err)
	}
	log, err := os.ReadFile(os.Getenv("HISTORY_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	const prefix = `limactl list
colima list
limactl start
limactl stop
limactl list
colima start
colima stop
colima list
podman info
docker info
docker ps
docker rm
deadbeef
docker run
`
	if !strings.HasPrefix(string(log), prefix) {
		t.Fatalf("unexpected lifecycle:\n%s", log)
	}
	fields := strings.Fields(strings.TrimPrefix(string(log), prefix))
	if len(fields) != 6 || !strings.HasPrefix(fields[0], "queryman-test-") || fields[1] != "io.queryman.test.owner=test" || fields[2] != "io.queryman.test.run="+fields[0] || strings.Join(fields[3:], " ") != "docker rm "+fields[0] {
		t.Fatalf("unexpected labels or cleanup: %s", log)
	}
}

func TestMySQLLock(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	owner, unlock, err := lockMySQL(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, release, err := lockMySQL(ctx); !errors.Is(err, context.DeadlineExceeded) {
		if release != nil {
			release()
		}
		t.Fatalf("second helper did not wait for the first: %v", err)
	}
	unlock()
	again, release, err := lockMySQL(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if owner == "" || owner != again {
		t.Fatal("owner must persist across runs")
	}
}

func TestMySQLUnconfirmedStopFails(t *testing.T) {
	for _, state := range []string{"Running", "Unknown"} {
		t.Run(state, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			t.Setenv("LIMA_INSTANCE", "default")
			t.Setenv("STATE", state)
			t.Setenv("MARKER", filepath.Join(dir, "started"))
			script := `#!/bin/sh
case "$1" in
 list) if [ -f "$MARKER" ]; then echo "default $STATE"; else echo "default Stopped"; fi;;
 start) echo started > "$MARKER"; exit 1;;
 stop) echo "stop failed" >&2; exit 1;;
esac
`
			if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			_, _, err := tryMySQL(t.Context(), "test", mysqlRuntimes())
			if err == nil || !strings.Contains(err.Error(), "stop failed") {
				t.Fatalf("lost cleanup error: %v", err)
			}
		})
	}
}

func TestMySQLLockFailureReply(t *testing.T) {
	t.Setenv("HOME", os.DevNull)
	t.Setenv("XDG_CACHE_HOME", os.DevNull)
	_, cleanup, err := startTestMySQL(t)
	if cleanup == nil {
		t.Fatalf("helper did not start: %v", err)
	}
	if waitErr := cleanup(); waitErr != nil {
		t.Fatalf("lock failure reported as cleanup failure: %v", waitErr)
	}
	if err == nil || !strings.Contains(err.Error(), "MySQL test lock:") {
		t.Fatalf("missing lock failure: %v", err)
	}
}
