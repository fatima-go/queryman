package queryman

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// Start at most one disposable database, and only when a MySQL test runs.
var testMySQL struct {
	once    sync.Once
	dsn     string
	err     error
	cleanup func() error
}

func integrationDSN(t *testing.T, params string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("MySQL disabled by -short")
	}
	testMySQL.once.Do(func() {
		testMySQL.dsn, testMySQL.cleanup, testMySQL.err = startTestMySQL(t)
	})
	if testMySQL.err != nil {
		if os.Getenv("QUERYMAN_REQUIRE_MYSQL") == "true" {
			t.Fatalf("MySQL required: %v", testMySQL.err)
		}
		t.Skipf("no disposable MySQL available: %v", testMySQL.err)
	}
	return testMySQL.dsn + "?" + params
}

type containerCLI []string

func (cli containerCLI) run(timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli[0], append(cli[1:], args...)...)
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("%w: %.300s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

type mysqlRuntime struct {
	cli         containerCLI
	isStopped   func() bool
	start, stop containerCLI // only for an existing, stopped VM
}

func limaStatus(instance string) string {
	status, _ := containerCLI{"limactl"}.run(5*time.Second, "list", "--format", "{{.Name}} {{.Status}}", instance)
	return status
}

type colimaProfile struct{ Name, Status, Runtime string }

func defaultColima() colimaProfile {
	profiles, _ := containerCLI{"colima"}.run(5*time.Second, "list", "--json")
	for _, line := range strings.Split(profiles, "\n") {
		var profile colimaProfile
		if json.Unmarshal([]byte(line), &profile) == nil && profile.Name == "default" {
			return profile
		}
	}
	return colimaProfile{}
}

func mysqlRuntimes() []mysqlRuntime {
	var runtimes []mysqlRuntime
	// Only use the selected Lima instance. Other VMs may be unrelated.
	instance := os.Getenv("LIMA_INSTANCE")
	if instance == "" {
		instance = "default"
	}
	status := limaStatus(instance)
	if status == instance+" Running" || status == instance+" Stopped" {
		vm := mysqlRuntime{cli: containerCLI{"limactl", "shell", instance, "nerdctl"}}
		if status == instance+" Stopped" {
			vm.start = containerCLI{"limactl", "start", "--tty=false", instance}
			vm.stop = containerCLI{"limactl", "stop", instance}
			vm.isStopped = func() bool { return limaStatus(instance) == instance+" Stopped" }
		}
		runtimes = append(runtimes, vm)
	}

	// Colima manages a separate Lima instance and can use Docker or containerd.
	if profile := defaultColima(); profile.Name != "" {
		engine := "docker"
		if profile.Runtime == "containerd" {
			engine = "nerdctl"
		}
		vm := mysqlRuntime{cli: containerCLI{"colima", "ssh", "--", engine}}
		if profile.Status == "Stopped" {
			vm.start = containerCLI{"colima", "start", "--activate=false"}
			vm.stop = containerCLI{"colima", "stop"}
			vm.isStopped = func() bool { return defaultColima().Status == "Stopped" }
		}
		runtimes = append(runtimes, vm)
	}
	return append(runtimes, mysqlRuntime{cli: containerCLI{"podman"}}, mysqlRuntime{cli: containerCLI{"docker"}})
}

func tryMySQL(ctx context.Context, owner string, runtimes []mysqlRuntime) (mysqlReply, func() error, error) {
	var failures []error
	for _, runtime := range runtimes {
		if ctx.Err() != nil {
			return mysqlReply{}, nil, ctx.Err()
		}
		if owner == "" && runtime.start != nil {
			continue
		}
		dsn, cleanup, err := runtime.startMySQL(ctx, owner)
		if err == nil {
			return mysqlReply{DSN: dsn, Engine: strings.Join(runtime.cli, " ")}, cleanup, nil
		}
		failures = append(failures, fmt.Errorf("%s: %w", runtime.cli[0], err))
		if cleanupErr := cleanup(); cleanupErr != nil {
			return mysqlReply{}, nil, errors.Join(err, cleanupErr)
		}
	}
	return mysqlReply{Failure: errors.Join(failures...).Error()}, nil, nil
}

func (r mysqlRuntime) startMySQL(ctx context.Context, owner string) (string, func() error, error) {
	var name string
	cleanup := func() error {
		var removeErr, stopErr error
		if name != "" {
			_, removeErr = r.cli.run(30*time.Second, "rm", "-f", "-v", name)
			// --rm may have already removed a container that exited on startup.
			if removeErr != nil {
				ids, err := r.cli.run(10*time.Second, "ps", "-aq", "--filter", "name="+name)
				if err == nil && ids == "" {
					removeErr = nil
				}
			}
		}
		if r.stop != nil {
			_, stopErr = r.stop.run(time.Minute)
			// A failed start can leave an already stopped VM. Only continue
			// to another engine when the VM manager confirms that state.
			if stopErr != nil && r.isStopped != nil && r.isStopped() {
				stopErr = nil
			}
		}
		return errors.Join(removeErr, stopErr)
	}
	if r.start != nil {
		if _, err := r.start.run(3 * time.Minute); err != nil {
			return "", cleanup, err
		}
	}
	if ctx.Err() != nil {
		return "", cleanup, ctx.Err()
	}
	if _, err := r.cli.run(10*time.Second, "info"); err != nil {
		return "", cleanup, err
	}
	if owner != "" {
		ids, err := r.cli.run(10*time.Second, "ps", "-aq", "--filter", "label=io.queryman.test.owner="+owner)
		if err != nil {
			return "", cleanup, err
		}
		for _, id := range strings.Fields(ids) {
			if _, err := r.cli.run(30*time.Second, "rm", "-f", "-v", id); err != nil {
				return "", cleanup, err
			}
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", cleanup, err
	}
	addr := listener.Addr().String()
	listener.Close()
	password := rand.Text()
	name = "queryman-test-" + strings.ToLower(rand.Text())
	_, err = r.cli.run(3*time.Minute, "run", "-d", "--rm", "--name", name, "--label", "io.queryman.test.owner="+owner, "--label", "io.queryman.test.run="+name, "-p", addr+":3306",
		"-e", "MYSQL_RANDOM_ROOT_PASSWORD=yes", "-e", "MYSQL_DATABASE=queryman_test",
		"-e", "MYSQL_USER=qm", "-e", "MYSQL_PASSWORD="+password,
		"docker.io/library/mysql:8.4", "--lower-case-table-names=1")
	if err != nil {
		return "", cleanup, err
	}
	dsn := "qm:" + password + "@tcp(" + addr + ")/queryman_test"
	// The forwarded port may accept connections before MySQL is ready.
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.Net, cfg.Addr, cfg.DBName = "qm", password, "tcp", addr, "queryman_test"
	cfg.Timeout, cfg.ReadTimeout = time.Second, 2*time.Second
	cfg.Logger = &mysql.NopLogger{}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return "", cleanup, err
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for {
		if err = db.PingContext(ctx); err == nil {
			return dsn, cleanup, nil
		}
		select {
		case <-ctx.Done():
			return "", cleanup, fmt.Errorf("MySQL readiness: %w", err)
		case <-time.After(500 * time.Millisecond):
		}
	}
}
