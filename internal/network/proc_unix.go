//go:build !windows

package network

import (
	"os"
	"os/exec"
	"syscall"
)

func configurePlayitWindow(_ *exec.Cmd) {}

func signalSidecarGraceful(p *os.Process) {
	if p != nil {
		_ = p.Signal(syscall.SIGTERM)
	}
}

func terminateSidecarProcess(p *os.Process) {
	if p != nil {
		_ = p.Kill()
	}
}
