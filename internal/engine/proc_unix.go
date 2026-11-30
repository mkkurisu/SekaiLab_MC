//go:build !windows

package engine

import (
	"os"
	"os/exec"
)

func configureCmdWindow(_ *exec.Cmd) {}

// killProcessTree terminates a process on Unix platforms.
func killProcessTree(p *os.Process) {
	if p != nil {
		_ = p.Kill()
	}
}
