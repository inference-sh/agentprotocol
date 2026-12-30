//go:build !unix

package harness

import (
	"context"
	"errors"
	"os/exec"
)

func ownProcessGroup(cmd *exec.Cmd) {}

func newProcessGroup(cmd *exec.Cmd) {}

func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

var errNoLock = errors.New("harness: file locks are not supported on this platform")

func lockFile(ctx context.Context, path string) (func(), error) { return nil, errNoLock }
