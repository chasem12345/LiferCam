package child

import (
	"os/exec"
	"syscall"
)

// tie asks the kernel to kill the child when its parent goes. Strictly it is
// the parent THREAD (prctl PR_SET_PDEATHSIG); the Go runtime ends a thread
// only when a goroutine that locked one returns without unlocking it, which
// nothing that starts a child in LiferCam does.
func tie(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}
