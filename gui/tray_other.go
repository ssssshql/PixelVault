//go:build !windows

package main

func repairAutoStart() error          { return nil }
func GetAutoStart() (bool, error)     { return false, nil }
func SetAutoStart(enabled bool) error { return nil }

type trayHandle struct{}

func startTray(_ []byte, _, _, _ func()) *trayHandle { return &trayHandle{} }
func (t *trayHandle) Close()                         {}
