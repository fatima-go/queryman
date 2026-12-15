package queryman

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
)

const helperArg = "--queryman-mysql-helper"

type mysqlReply struct {
	DSN, Engine, Failure string
}

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == helperArg {
		if err := serveMySQL(); err != nil {
			fmt.Fprintln(os.Stderr, "MySQL test helper:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	code := m.Run()
	if testMySQL.cleanup != nil {
		if err := testMySQL.cleanup(); err != nil {
			fmt.Fprintln(os.Stderr, "MySQL test cleanup:", err)
			code = 1
		}
	}
	os.Exit(code)
}

// Keep the runtime in a separate process. Closing stdin, including on panic,
// test timeout or termination of the test binary, releases the database.
func startTestMySQL(t *testing.T) (string, func() error, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	cmd := exec.Command(exe, helperArg)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return "", nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return "", nil, err
	}
	if err = cmd.Start(); err != nil {
		return "", nil, err
	}
	cleanup := func() error { in.Close(); return cmd.Wait() }
	var reply mysqlReply
	if err = json.NewDecoder(out).Decode(&reply); err != nil {
		return "", cleanup, fmt.Errorf("MySQL helper response failed (see stderr): %w", err)
	}
	if reply.Failure != "" {
		return "", cleanup, errors.New(reply.Failure)
	}
	t.Logf("MySQL 8.4 via %s", reply.Engine)
	return reply.DSN, cleanup, nil
}

func serveMySQL() error {
	// A terminal signal can reach both processes. Finish cleanup even then.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() { io.Copy(io.Discard, os.Stdin); cancel() }()
	owner, unlock, err := lockMySQL(ctx)
	if err != nil {
		return json.NewEncoder(os.Stdout).Encode(mysqlReply{Failure: "MySQL test lock: " + err.Error()})
	}
	defer unlock()
	reply, cleanup, err := tryMySQL(ctx, owner, mysqlRuntimes())
	if err != nil {
		return err
	}
	if ctx.Err() == nil {
		err = json.NewEncoder(os.Stdout).Encode(reply)
		if err == nil && cleanup != nil {
			<-ctx.Done()
		}
	}
	if cleanup != nil {
		err = errors.Join(err, cleanup())
	}
	return err
}
