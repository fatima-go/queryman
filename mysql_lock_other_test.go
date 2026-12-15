//go:build !darwin && !linux && !freebsd && !openbsd && !netbsd && !dragonfly

package queryman

import "context"

// Without an advisory lock, use only running engines and per-run cleanup.
func lockMySQL(context.Context) (string, func(), error) {
	return "", func() {}, nil
}
