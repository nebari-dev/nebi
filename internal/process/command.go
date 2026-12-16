package process

import (
	"os/exec"
	"time"
)

// cancelWaitDelay bounds Wait once a command is cancelled: after it, Wait
// closes the command's output pipes and returns even if a process the cancel
// did not reach still holds them.
const cancelWaitDelay = 5 * time.Second

// Cmd is a command built by CommandContext. It is an exec.Cmd whose
// cancellation, through the context, stops the process and every process it
// started, not just the process itself. Use it like an exec.Cmd: set its
// fields, then Start and Wait, or Run.
//
// Its Start, Wait and Run must be used rather than the embedded exec.Cmd's. On Windows, Start puts the process in a job
// object before it runs, which is what lets cancel reach its children, and
// Wait closes the job once the command has ended. A process started through
// the embedded exec.Cmd still runs, but cancelling it stops only the process
// itself. Waiting through the embedded exec.Cmd leaves the job open, so
// whatever the command left running is stopped when this process exits.
type Cmd struct {
	*exec.Cmd
	tree processTree
}

// Start starts the command, as exec.Cmd.Start does.
func (c *Cmd) Start() error {
	return c.tree.start(c.Cmd)
}

// Wait waits for the command to exit, as exec.Cmd.Wait does.
func (c *Cmd) Wait() error {
	err := c.Cmd.Wait()
	c.tree.release()
	return err
}

// Run starts the command and waits for it, as exec.Cmd.Run does.
func (c *Cmd) Run() error {
	if err := c.Start(); err != nil {
		return err
	}
	return c.Wait()
}
