//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestAutoStart(t *testing.T) {
	// Exercise the Windows registry API without touching the user's login entries.
	dir := t.TempDir()
	path := `Software\PixelVaultTest-` + filepath.Base(filepath.Dir(dir))
	key, exists, err := registry.CreateKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	if exists {
		t.Fatal("test key already exists")
	}
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil {
			t.Error(err)
		}
	})
	original := runRegPath
	runRegPath = path
	defer func() { runRegPath = original }()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want := `"` + exe + `" --minimized`
	check := func(enabled bool, command string) {
		t.Helper()
		if got, err := GetAutoStart(); err != nil || got != enabled {
			t.Fatalf("GetAutoStart() = %v, %v; want %v", got, err, enabled)
		}
		got, _, err := key.GetStringValue(runRegName)
		if command == "" && err == registry.ErrNotExist {
			return
		}
		if err != nil || got != command || command == "" {
			t.Fatalf("registry = %q, %v; want %q", got, err, command)
		}
	}
	repair := func() {
		t.Helper()
		if err := repairAutoStart(); err != nil {
			t.Fatal(err)
		}
	}
	repair()
	check(false, "")
	if err := SetAutoStart(true); err != nil {
		t.Fatal(err)
	}
	check(true, want)

	// An existing second copy must not lose its registration. Removing
	// the old file then models a portable upgrade from gpix.exe.
	old := filepath.Join(dir, "旧版本 gpix.exe")
	if err := os.WriteFile(old, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := key.SetStringValue(runRegName, autoStartCommand(old)); err != nil {
		t.Fatal(err)
	}
	repair()
	check(false, autoStartCommand(old))
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	check(false, autoStartCommand(old))
	repair()
	check(true, want)

	for _, custom := range []string{
		`"` + exe + `"`, want + " --extra", `"gpix.exe" --minimized`,
		`"\\server\share\gpix.exe" --minimized`, `"` + old + `" --other "x.exe" --minimized`,
	} {
		if err := key.SetStringValue(runRegName, custom); err != nil {
			t.Fatal(err)
		}
		repair()
		check(false, custom)
	}
	upper := autoStartCommand(strings.ToUpper(exe))
	if err := key.SetStringValue(runRegName, upper); err != nil {
		t.Fatal(err)
	}
	repair()
	check(true, upper)
	if err := SetAutoStart(false); err != nil {
		t.Fatal(err)
	}
	repair()
	check(false, "")
}
