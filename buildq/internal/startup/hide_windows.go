package startup

import (
	"os/exec"
	"syscall"
)

// hide keeps PowerShell's window from flashing up when the service calls it.
func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
