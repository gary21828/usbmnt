package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"
)

// mockBackend records what the UI asks it to do.
type mockBackend struct {
	mounts, unmounts, ejects []string
}

func (m *mockBackend) Name() string    { return "mock" }
func (m *mockBackend) NeedsRoot() bool { return false }
func (m *mockBackend) CanEject() bool  { return true }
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

func updateModel(t *testing.T, m model, msg tea.Msg) (model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	updated, ok := next.(model)
	if !ok {
		t.Fatalf("Update returned %T, want model", next)
	}
	return updated, cmd
}

func completeMockOp(t *testing.T, m model, cmd tea.Cmd) model {
	t.Helper()
	if !m.busy || cmd == nil {
		t.Fatal("expected a pending operation")
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("expected an operation and spinner batch, got %T", msg)
	}
	// beginOp puts the mock operation first. Don't run the spinner or rescan.
	result := batch[0]()
	op, ok := result.(opResultMsg)
	if !ok {
		t.Fatalf("expected an operation result, got %T", result)
	}
	updated, _ := updateModel(t, m, op)
	return updated
}

func TestCursorMovement(t *testing.T) {
	m := newModel(&mockBackend{}, fakeRows(), false)
	m, _ = updateModel(t, m, keyPress("down"))
	if m.cursor != 1 {
		t.Fatalf("cursor = %d, want 1", m.cursor)
	}
	m, _ = updateModel(t, m, keyPress("up"))
	if m.cursor != 0 {
		t.Fatalf("cursor = %d, want 0", m.cursor)
	}
	m, _ = updateModel(t, m, keyPress("G"))
	if m.cursor != 1 {
		t.Fatalf("cursor = %d, want 1 (last)", m.cursor)
	}
	m, _ = updateModel(t, m, keyPress("g"))
	if m.cursor != 0 {
		t.Fatalf("cursor = %d, want 0 (first)", m.cursor)
	}
}

func TestMountUnmountKeys(t *testing.T) {
	backend := &mockBackend{}
	m := newModel(backend, fakeRows(), false)

	// Enter on an unmounted partition should mount.
	m, cmd := updateModel(t, m, keyPress("enter"))
	m = completeMockOp(t, m, cmd)
	if m.busy || m.statusLvl != lvlOK || m.status != "mounted /dev/sdb1 at /run/media/test/sdb1" {
		t.Fatalf("unexpected mount state: busy=%t, status=%q", m.busy, m.status)
	}
	if len(backend.mounts) != 1 || backend.mounts[0] != "/dev/sdb1" {
		t.Fatalf("mounts = %v", backend.mounts)
	}

	// Move to the mounted one and unmount.
	m, _ = updateModel(t, m, keyPress("down"))
	m, cmd = updateModel(t, m, keyPress("u"))
	m = completeMockOp(t, m, cmd)
	if m.busy || m.statusLvl != lvlOK || m.status != "unmounted /dev/sdb2" {
		t.Fatalf("unexpected unmount state: busy=%t, status=%q", m.busy, m.status)
	}
	if len(backend.unmounts) != 1 || backend.unmounts[0] != "/dev/sdb2" {
		t.Fatalf("unmounts = %v", backend.unmounts)
	}
}

func TestHelpOverlay(t *testing.T) {
	m := newModel(&mockBackend{}, fakeRows(), false)
	m, _ = updateModel(t, m, keyPress("?"))
	if !m.help {
		t.Fatal("help overlay should be shown")
	}
	m, _ = updateModel(t, m, keyPress("?"))
	if m.help {
		t.Fatal("help overlay should be hidden")
	}
}

func TestToggleAll(t *testing.T) {
	m := newModel(&mockBackend{}, fakeRows(), false)
	if m.showAll {
		t.Fatal("should start in USB-only mode")
	}
	m, _ = updateModel(t, m, keyPress("a"))
	if !m.showAll {
		t.Fatal("should now show all disks")
	}
}

func TestViewContainsDevice(t *testing.T) {
	m := newModel(&mockBackend{}, fakeRows(), false)
	view := m.View().Content
	if !strings.Contains(view, "/dev/sdb1") {
		t.Fatalf("view missing device path:\n%s", view)
	}
	if !strings.Contains(view, "STICK") {
		t.Fatalf("view missing label:\n%s", view)
	}
}

func TestWidth(t *testing.T) {
	// Just ensure the width helper does not panic on typical strings.
	_ = runewidth.StringWidth("hello 世界")
}
