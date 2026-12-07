//go:build !windows

package app

import "os/exec"

func configureHiddenCmd(_ *exec.Cmd) {}
