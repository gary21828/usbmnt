package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

// Backend performs the actual mount / unmount work.
type Backend interface {
	// Name is shown in the UI header.
	Name() string
	// NeedsRoot reports whether the backend requires elevated privileges.
	NeedsRoot() bool
	// Mount mounts p and returns the mountpoint it ended up at.
	Mount(p Partition) (string, error)
	// Unmount unmounts p.
	Unmount(p Partition) error
	// Eject powers the whole disk down after unmounting it (safely remove).
	Eject(disk Disk) error
	// CanEject reports whether Eject is supported at all.
	CanEject() bool
}

// checkEnvironment verifies the external tools usbmnt relies on and picks the
// best available mount backend. Non-fatal problems are reported through warn
// (which may be nil); an error means usbmnt cannot run at all.
//
// Dependencies:
//   - lsblk (util-linux) is always required: without it no devices can be
//     listed.
//   - udisks2 is the preferred backend (no root needed). If it is installed
//     but not responding, usbmnt warns and falls back to mount(8).
//   - mount(8)/umount(8) work everywhere but need root privileges.
func checkEnvironment(warn func(string)) (Backend, error) {
	if _, err := exec.LookPath("lsblk"); err != nil {
		return nil, errors.New("lsblk is required to list block devices (it ships with util-linux)")
	}

	_, udisksErr := exec.LookPath("udisksctl")
	_, mountErr := exec.LookPath("mount")
	_, umountErr := exec.LookPath("umount")
	haveSysMount := mountErr == nil && umountErr == nil

	if udisksErr == nil {
		err := udisksReachable()
		if err == nil {
			return udisksBackend{}, nil
		}
		if !haveSysMount {
			return nil, fmt.Errorf("udisks2 is installed but not responding (%v) and mount(8)/umount(8) are not available either", err)
		}
		warnf(warn, "udisks2 is installed but not responding: %v", err)
		warnf(warn, "falling back to mount(8), which requires root privileges")
		return sysMountBackend{}, nil
	}

	if haveSysMount {
		return sysMountBackend{}, nil
	}
	return nil, errors.New("no way to mount devices: install udisks2 (recommended, no root needed) or make sure mount(8) is available")
}

// udisksReachable probes whether the udisks2 daemon answers, so a broken
// install is detected at startup instead of at the first mount attempt.
func udisksReachable() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "udisksctl", "status")
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("timed out talking to the udisks2 daemon")
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func warnf(warn func(string), format string, args ...any) {
	if warn != nil {
		warn(fmt.Sprintf(format, args...))
	}
}

// ---------------------------------------------------------------------------
// udisks2 backend
// ---------------------------------------------------------------------------

type udisksBackend struct{}

func (udisksBackend) Name() string    { return "udisks2" }
func (udisksBackend) NeedsRoot() bool { return false }
func (udisksBackend) CanEject() bool  { return true }

func (udisksBackend) Mount(p Partition) (string, error) {
	out, err := run("udisksctl", "mount", "-b", p.Path)
	if err != nil {
		return "", annotateMountError(err)
	}
	// "Mounted /dev/sdb1 at /run/media/user/LABEL."
	if i := strings.Index(out, " at "); i >= 0 {
		mp := strings.TrimSpace(out[i+4:])
		mp = strings.TrimRight(mp, ".")
		return mp, nil
	}
	return "", nil
}

func (udisksBackend) Unmount(p Partition) error {
	_, err := run("udisksctl", "unmount", "-b", p.Path)
	return annotateUnmountError(err)
}

func (udisksBackend) Eject(disk Disk) error {
	_, err := run("udisksctl", "power-off", "-b", disk.Path)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "busy") {
		return fmt.Errorf("%w — close programs that are still using the disk", err)
	}
	return err
}

// ---------------------------------------------------------------------------
// mount(8) backend
// ---------------------------------------------------------------------------

type sysMountBackend struct{}

func (sysMountBackend) Name() string    { return "mount(8)" }
func (sysMountBackend) NeedsRoot() bool { return true }
func (sysMountBackend) CanEject() bool  { return false }

func (sysMountBackend) Mount(p Partition) (string, error) {
	mp, err := mountpointFor(p)
	if err != nil {
		return "", err
	}
	created := false
	if _, statErr := os.Stat(mp); errors.Is(statErr, os.ErrNotExist) {
		created = true
	}
	if err := os.MkdirAll(mp, 0o755); err != nil {
		return "", err
	}
	args := []string{p.Path, mp}
	if opts := mountOptions(p.FSType); opts != "" {
		args = append([]string{"-o", opts}, args...)
	}
	if _, err := run("mount", args...); err != nil {
		if created {
			// Only clean up a directory this mount attempt created.
			_ = os.Remove(mp)
		}
		return "", annotateMountError(err)
	}
	return mp, nil
}

func (sysMountBackend) Unmount(p Partition) error {
	target := p.Path
	if len(p.Mountpoints) > 0 {
		target = p.Mountpoints[0]
	}
	_, err := run("umount", target)
	return annotateUnmountError(err)
}

func (sysMountBackend) Eject(Disk) error {
	return errors.New("eject requires the udisks2 backend")
}

// invokingUser returns the user that should own files on the mounted
// filesystem. When usbmnt was restarted with sudo, that is the original user,
// not root.
func invokingUser() (*user.User, error) {
	if name := os.Getenv("SUDO_USER"); name != "" {
		if u, err := user.Lookup(name); err == nil {
			return u, nil
		}
	}
	return user.Current()
}

// mountpointFor builds /run/media/<user>/<label>, matching what udisks does.
func mountpointFor(p Partition) (string, error) {
	u, err := invokingUser()
	if err != nil {
		return "", err
	}
	label := p.Label
	if label == "" {
		label = p.Name
	}
	// Keep only characters that are safe in a path component.
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '_'
	}, label)
	if clean == "" || clean == "." || clean == ".." {
		clean = p.Name
	}
	return filepath.Join("/run/media", u.Username, clean), nil
}

// mountOptions returns options appropriate for the filesystem type.
func mountOptions(fstype string) string {
	u, err := invokingUser()
	if err != nil {
		return ""
	}
	switch strings.ToLower(fstype) {
	case "vfat", "fat", "msdos", "exfat", "ntfs", "ntfs3", "fuseblk":
		return fmt.Sprintf("uid=%s,gid=%s", u.Uid, u.Gid)
	default:
		return ""
	}
}

func annotateMountError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "already mounted") {
		return fmt.Errorf("%s (already mounted)", msg)
	}
	if strings.Contains(msg, "polkit") || strings.Contains(msg, "Not authorized") {
		return fmt.Errorf("%s — polkit denied the action; try running usbmnt with sudo", msg)
	}
	return err
}

func annotateUnmountError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "target is busy") || strings.Contains(msg, "busy") {
		return fmt.Errorf("%s — close programs that are still using the stick", msg)
	}
	return err
}

// opTimeout bounds mount / unmount / eject calls so the interface cannot get
// stuck on a wedged device or a hung helper.
const opTimeout = 60 * time.Second

// run executes a command and returns combined output on error.
func run(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("%s: timed out after %s", name, opTimeout)
		}
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s: %s", name, msg)
	}
	return strings.TrimSpace(string(out)), nil
}
