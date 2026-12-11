package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakePath builds a directory of stub executables and sets it as PATH.
// The map maps tool name -> exit code of the stub (empty script = success).
func fakePath(t *testing.T, exitCodes map[string]int) {
	t.Helper()
	dir := t.TempDir()
	for name, code := range exitCodes {
		script := "#!/bin/sh\nexit " + itoa(code) + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	return strings.Repeat("x", 0) + fmtInt(i)
}

func fmtInt(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return fmtInt(i/10) + string(rune('0'+i%10))
}

func collectWarnings() (func(string), *[]string) {
	var got []string
	return func(msg string) { got = append(got, msg) }, &got
}

func TestCheckEnvironmentHealthyUDisks(t *testing.T) {
	fakePath(t, map[string]int{"lsblk": 0, "udisksctl": 0, "mount": 0})
	warn, warns := collectWarnings()

	b, err := checkEnvironment(warn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := b.(udisksBackend); !ok {
		t.Fatalf("backend = %T, want udisksBackend", b)
	}
	if len(*warns) != 0 {
		t.Fatalf("warnings = %v, want none", *warns)
	}
}

func TestCheckEnvironmentBrokenUDisksFallsBack(t *testing.T) {
	fakePath(t, map[string]int{"lsblk": 0, "udisksctl": 1, "mount": 0, "umount": 0})
	warn, warns := collectWarnings()

	b, err := checkEnvironment(warn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := b.(sysMountBackend); !ok {
		t.Fatalf("backend = %T, want sysMountBackend", b)
	}
	if !b.NeedsRoot() {
		t.Fatal("fallback backend should need root")
	}
	joined := strings.Join(*warns, "\n")
	for _, want := range []string{"not responding", "falling back to mount(8)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings missing %q: %v", want, *warns)
		}
	}
}

func TestCheckEnvironmentBrokenUDisksNoMount(t *testing.T) {
	fakePath(t, map[string]int{"lsblk": 0, "udisksctl": 1})

	_, err := checkEnvironment(nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "not responding") || !strings.Contains(err.Error(), "mount(8)") {
		t.Fatalf("error = %v", err)
	}
}

func TestCheckEnvironmentMissingLSBlk(t *testing.T) {
	fakePath(t, nil) // nothing on PATH at all

	_, err := checkEnvironment(nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "lsblk") {
		t.Fatalf("error = %v", err)
	}
}

func TestCheckEnvironmentNoBackend(t *testing.T) {
	// lsblk exists but neither udisksctl nor mount.
	fakePath(t, map[string]int{"lsblk": 0})

	_, err := checkEnvironment(nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "no way to mount") {
		t.Fatalf("error = %v", err)
	}
}

func TestCheckEnvironmentMountPair(t *testing.T) {
	fakePath(t, map[string]int{"lsblk": 0, "mount": 0, "umount": 0})
	warn, warns := collectWarnings()

	b, err := checkEnvironment(warn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := b.(sysMountBackend); !ok {
		t.Fatalf("backend = %T, want sysMountBackend", b)
	}
	if len(*warns) != 0 {
		t.Fatalf("warnings = %v, want none (sudo prompt handles this)", *warns)
	}
}

func TestCheckEnvironmentMountWithoutUmount(t *testing.T) {
	fakePath(t, map[string]int{"lsblk": 0, "mount": 0})

	if _, err := checkEnvironment(nil); err == nil || !strings.Contains(err.Error(), "no way to mount") {
		t.Fatalf("expected no usable mount backend, got %v", err)
	}
}
