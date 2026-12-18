package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"strings"
	"time"
)

// EnvServerTokenHelper names a program that prints an access token for the
// team server on its standard output. It is for a host that signs the
// user in itself and hands nebi the token, such as JupyterHub: a
// connection made with an access token (nebi server connect
// --token-stdin) then gets a new token from the program when its token is
// about to expire or the server refuses it, instead of expiring.
//
// The value is the program alone, a path or a name on PATH, with no
// arguments: write a script for anything more. It runs with the
// environment of the nebi process, and has serverTokenHelperTimeout to
// answer. The token must be for the user the connection was made for.
const EnvServerTokenHelper = "NEBI_SERVER_TOKEN_HELPER"

// serverTokenHelperTimeout is how long the token helper has to print a
// token.
const serverTokenHelperTimeout = 30 * time.Second

// maxServerTokenBytes caps what is read of the helper's output, as the
// CLI caps a token read from stdin.
const maxServerTokenBytes = 64 << 10

// ServerTokenSource returns the server SDK's Options.TokenSource: a
// function that runs the program NEBI_SERVER_TOKEN_HELPER names and
// returns the token it prints, or nil when the variable is not set.
func ServerTokenSource() func(ctx context.Context) (string, error) {
	helper := strings.TrimSpace(os.Getenv(EnvServerTokenHelper))
	if helper == "" {
		return nil
	}
	return func(ctx context.Context) (string, error) {
		return runServerTokenHelper(ctx, helper)
	}
}

// runServerTokenHelper runs helper and returns the token it printed,
// without the white space around it. The error never holds the output: it
// may be a token.
func runServerTokenHelper(ctx context.Context, helper string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, serverTokenHelperTimeout)
	defer cancel()
	var stdout, stderr cappedBuffer
	stdout.max, stderr.max = maxServerTokenBytes, 4<<10
	cmd := osexec.CommandContext(ctx, helper)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("%s (%s) did not answer in %s", EnvServerTokenHelper, helper, serverTokenHelperTimeout)
		}
		if detail := firstLine(stderr.buf.String()); detail != "" {
			return "", fmt.Errorf("%s (%s) failed: %w: %s", EnvServerTokenHelper, helper, err, detail)
		}
		return "", fmt.Errorf("%s (%s) failed: %w", EnvServerTokenHelper, helper, err)
	}
	if stdout.truncated {
		return "", fmt.Errorf("%s (%s) printed more than %d bytes", EnvServerTokenHelper, helper, maxServerTokenBytes)
	}
	token := strings.TrimSpace(stdout.buf.String())
	if token == "" {
		return "", fmt.Errorf("%s (%s) printed no token", EnvServerTokenHelper, helper)
	}
	return token, nil
}

// cappedBuffer keeps the first max bytes written to it and drops the
// rest, so a helper that prints without end cannot fill the memory.
type cappedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room < len(p) {
		b.truncated = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

// firstLine is the first line of s that is not blank, without the white
// space around it.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}
