//go:build !windows

package weblogin

import (
	"errors"
	"time"
)

// Result mirrors the Windows implementation's return shape.
type Result struct {
	Token string
	Err   error
}

// Open is unsupported off Windows; the app falls back to the manual paste flow.
func Open(timeout time.Duration) Result {
	return Result{Err: errors.New("内嵌登录窗口仅支持 Windows")}
}
