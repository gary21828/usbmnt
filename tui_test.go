package main

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"
)

// mockBackend records what the UI asks it to do.
type mockBackend struct {
	mounts, unmounts, ejects []string
}

func (m *mockBackend) Name() string    { return "mock" }
func (m *mockBackend) NeedsRoot() bool { return false }
func (m *mockBackend) Mount(p Partition) (string, error) {
	m.mounts = append(m.mounts, p.Path)
	return "/run/media/test/" + p.Name, nil
}
func (m *mockBackend) Unmount(p Partition) error {
	m.unmounts = append(m.unmounts, p.Path)
	return nil
}
func (m *mockBackend) Eject(d Disk) error {
	m.ejects = append(m.ejects, d.Path)
	return nil
}

func fakeRows() []Partition {
	return []Partition{
		{Path: "/dev/sdb1", Name: "sdb1", Size: 15_000_000_000, FSType: "vfat", Label: "STICK",
			DiskPath: "/dev/sdb", DiskModel: "Kingston DataTraveler",
			DiskSize: 31_000_000_000, DiskTransport: "usb", USB: true, UsagePct: -1},
		{Path: "/dev/sdb2", Name: "sdb2", Size: 1_000_000_000, FSType: "ext4",
			DiskPath: "/dev/sdb", DiskModel: "Kingston DataTraveler",
			DiskSize: 31_000_000_000, DiskTransport: "usb", USB: true,
			Mountpoints: []string{"/run/media/test/sdb2"}, UsagePct: 42},
	}
}

// keyPress builds a KeyPressMsg the way the terminal would deliver it.
func keyPress(s string) tea.KeyPressMsg {
	specials := map[string]rune{
		"enter": tea.KeyEnter, "up": tea.KeyUp, "down": tea.KeyDown,
		"home": tea.KeyHome, "end": tea.KeyEnd, "esc": tea.KeyEscape,
	}
	if code, ok := specials[s]; ok {
		return tea.KeyPressMsg{Code: code}
	}
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}

func TestCursorMovement(t *testing.T) {
	m := newModel(mockBackend{}, fakeRows(), false)
	m, _ = m.Update(keyPress("down"))
	if m.cursor != 1 {
		t.Fatalf("cursor = %d, want 1", m.cursor)
	}
	m, _ = m.Update(keyPress("up"))
	if m.cursor != 0 {
		t.Fatalf("cursor = %d, want 0", m.cursor)
	}
	m, _ = m.Update(keyPress("G"))
	if m.cursor != 1 {
		t.Fatalf("cursor = %d, want 1 (last)", m.cursor)
	}
	m, _ = m.Update(keyPress("g"))
	if m.cursor != 0 {
		t.Fatalf("cursor = %d, want 0 (first)", m.cursor)
	}
}

func TestMountUnmountKeys(t *testing.T) {
	backend := &mockBackend{}
	m := newModel(backend, fakeRows(), false)

	// Enter on an unmounted partition should mount.
	m, cmd := m.Update(keyPress("enter"))
	if cmd == nil {
		t.Fatal("expected a command")
	}
	// Simulate the result message.
	m, _ = m.Update(opResultMsg{path: "/dev/sdb1", verb: "mount", mp: "/run/media/test/sdb1"})
	if len(backend.mounts) != 1 || backend.mounts[0] != "/dev/sdb1" {
		t.Fatalf("mounts = %v", backend.mounts)
	}

	// Move to the mounted one and unmount.
	m, _ = m.Update(keyPress("down"))
	m, cmd = m.Update(keyPress("u"))
	if cmd == nil {
		t.Fatal("expected a command")
	}
	m, _ = m.Update(opResultMsg{path: "/dev/sdb2", verb: "unmount"})
	if len(backend.unmounts) != 1 || backend.unmounts[0] != "/dev/sdb2" {
		t.Fatalf("unmounts = %v", backend.unmounts)
	}
}

func TestHelpOverlay(t *testing.T) {
	m := newModel(mockBackend{}, fakeRows(), false)
	m, _ = m.Update(keyPress("?"))
	if !m.help {
		t.Fatal("help overlay should be shown")
	}
	m, _ = m.Update(keyPress("?"))
	if m.help {
		t.Fatal("help overlay should be hidden")
	}
}

func TestToggleAll(t *testing.T) {
	m := newModel(mockBackend{}, fakeRows(), false)
	if m.showAll {
		t.Fatal("should start in USB-only mode")
	}
	m, _ = m.Update(keyPress("a"))
	if !m.showAll {
		t.Fatal("should now show all disks")
	}
}

func TestViewContainsDevice(t *testing.T) {
	m := newModel(mockBackend{}, fakeRows(), false)
	view := m.View()
	if !strings.Contains(view, "/dev/sdb1") {
		t.Fatalf("view missing device path:\n%s", view)
	}
	if !strings.Contains(view, "STICK") {
		t.Fatalf("view missing label:\n%s", view)
	}
}

func TestWidth(t *testing.T) {
	// Just ensure the width helper does not panic on typical strings.
	_ = go-runewidth.StringWidth("hello 世界")
}
