//go:build unix

package process

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// CommandContext builds a command that runs in its own process group, so
// context cancellation kills the child processes package managers start,
// not just the process itself.
func CommandContext(ctx context.Context, name string, args []string) *Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	setCommandCancel(cmd)
	return &Cmd{Cmd: cmd}
}

// processTree needs nothing on unix: the process group set up by
// CommandContext already holds the process and every process it starts.
type processTree struct{}

func (processTree) start(cmd *exec.Cmd) error { return cmd.Start() }

func (processTree) release() {}

func setCommandCancel(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM); err != nil && err != syscall.ESRCH {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			return err
		}
		go func(pid int) {
			time.Sleep(2 * time.Second)
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}(cmd.Process.Pid)
		return nil
	}
	cmd.WaitDelay = cancelWaitDelay
}
