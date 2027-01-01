//go:build !windows

package startup

import "os/exec"

func hide(*exec.Cmd) {}
