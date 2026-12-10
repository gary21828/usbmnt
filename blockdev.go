package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"syscall"
)

// Partition is one mountable filesystem on a (USB) disk.
type Partition struct {
	Path          string   // /dev/sdb1
	Name          string   // sdb1
	Size          uint64   // bytes
	FSType        string   // vfat, ext4, luks, ...
	Label         string   // filesystem label, may be empty
	DiskPath      string   // /dev/sdb
	DiskModel     string   // "Kingston DataTraveler 3.0"
	DiskSize      uint64   // bytes
	DiskTransport string   // sata, usb, nvme, ...
	USB           bool     // parent disk sits on an usb bus
	Mountpoints   []string // where it is currently mounted (may be empty)

	// UsagePct is how full the first mountpoint is, 0-100, or -1 when the
	// filesystem is not mounted or usage could not be read.
	UsagePct int
}

// Disk is a physical disk as reported by lsblk.
type Disk struct {
	Path      string
	Name      string
	Transport string
	Removable bool
	Size      uint64
	Model     string
	Parts     []Partition
}

// ---------------------------------------------------------------------------
// lsblk JSON parsing
// ---------------------------------------------------------------------------

type lsblkDev struct {
	Name        string     `json:"name"`
	Path        string     `json:"path"`
	Type        string     `json:"type"`
	Tran        jstr       `json:"tran"`
	Size        uint64     `json:"size"`
	RM          flexBool   `json:"rm"`
	FSType      jstr       `json:"fstype"`
	Label       jstr       `json:"label"`
	Vendor      jstr       `json:"vendor"`
	Model       jstr       `json:"model"`
	Mountpoints jstrList   `json:"mountpoints"`
	Children    []lsblkDev `json:"children"`
}

// jstr is a JSON string that may legitimately be null.
type jstr string

func (s *jstr) UnmarshalJSON(v []byte) error {
	if string(v) == "null" {
		*s = ""
		return nil
	}
	var str string
	if err := json.Unmarshal(v, &str); err != nil {
		return err
	}
	*s = jstr(str)
	return nil
}

// jstrList is a JSON array of strings that may be null or a single string.
type jstrList []string

func (l *jstrList) UnmarshalJSON(v []byte) error {
	if string(v) == "null" {
		*l = nil
		return nil
	}
	var arr []string
	if err := json.Unmarshal(v, &arr); err == nil {
		*l = arr
		return nil
	}
	var str string
	if err := json.Unmarshal(v, &str); err != nil {
		return err
	}
	*l = jstrList{str}
	return nil
}

// flexBool tolerates true/false as well as 1/0 representations.
type flexBool bool

func (b *flexBool) UnmarshalJSON(v []byte) error {
	switch string(v) {
	case "true", "1":
		*b = true
	case "false", "0", "null":
		*b = false
	default:
		return fmt.Errorf("cannot unmarshal %s into bool", v)
	}
	return nil
}

// listPartitions returns the mountable filesystems. When usbOnly is true,
// only partitions whose parent disk is on the USB bus are returned.
func listPartitions(usbOnly bool) ([]Partition, error) {
	disks, err := listDisks()
	if err != nil {
		return nil, err
	}
	var out []Partition
	for _, d := range disks {
		if usbOnly && !d.isUSB() {
			continue
		}
		out = append(out, d.Parts...)
	}
	return out, nil
}

// listDisks runs lsblk and returns every physical disk that has at least one
// mountable filesystem, with those filesystems attached.
func listDisks() ([]Disk, error) {
	out, err := exec.Command("lsblk", "-J", "-b", "-o", "NAME,PATH,TYPE,TRAN,SIZE,RM,FSTYPE,LABEL,VENDOR,MODEL,MOUNTPOINTS").Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			msg := strings.TrimSpace(string(exitErr.Stderr))
			if msg == "" {
				msg = exitErr.Error()
			}
			low := strings.ToLower(msg)
			if strings.Contains(low, "unknown column") || strings.Contains(low, "invalid option") {
				msg += " (update util-linux for a recent lsblk)"
			}
			return nil, fmt.Errorf("lsblk: %s", msg)
		}
		return nil, fmt.Errorf("lsblk is required to list block devices (it ships with util-linux): %w", err)
	}

	return parseDisks(out)
}

// parseDisks turns `lsblk --json` output into disks with their mountable
// filesystems. It is separate from listDisks so it can be tested without
// touching the host's block devices.
func parseDisks(out []byte) ([]Disk, error) {
	var root struct {
		Blockdevices []lsblkDev `json:"blockdevices"`
	}
	if err := json.Unmarshal(out, &root); err != nil {
		return nil, fmt.Errorf("parsing lsblk JSON: %w", err)
	}

	var disks []Disk
	for _, dev := range root.Blockdevices {
		if dev.Type != "disk" {
			continue
		}
		d := Disk{
			Path:      dev.Path,
			Name:      dev.Name,
			Transport: string(dev.Tran),
			Removable: bool(dev.RM),
			Size:      dev.Size,
			Model:     strings.TrimSpace(string(dev.Vendor) + " " + string(dev.Model)),
		}
		walk(&dev, &d, &d.Parts)
		if len(d.Parts) == 0 {
			continue
		}
		disks = append(disks, d)
	}
	sort.Slice(disks, func(i, j int) bool { return disks[i].Path < disks[j].Path })
	return disks, nil
}

// walk collects mountable partitions from a device and its children.
func walk(dev *lsblkDev, disk *Disk, parts *[]Partition) {
	if isMountable(dev) {
		p := Partition{
			Path:          dev.Path,
			Name:          dev.Name,
			Size:          dev.Size,
			FSType:        string(dev.FSType),
			Label:         string(dev.Label),
			DiskPath:      disk.Path,
			DiskModel:     disk.Model,
			DiskSize:      disk.Size,
			DiskTransport: disk.Transport,
			USB:           disk.isUSB(),
			Mountpoints:   []string(dev.Mountpoints),
			UsagePct:      -1,
		}
		if len(p.Mountpoints) > 0 {
			p.UsagePct = usagePercent(p.Mountpoints[0])
		}
		*parts = append(*parts, p)
	}
	for i := range dev.Children {
		walk(&dev.Children[i], disk, parts)
	}
}

// isMountable reports whether a device is a filesystem we should offer to
// mount. Empty, swap and RAID members are skipped; LUKS is shown so the user
// can see it, even though it must be unlocked first.
func isMountable(dev *lsblkDev) bool {
	switch strings.ToLower(string(dev.FSType)) {
	case "", "swap", "linux_raid_member", "lvm2_member":
		return false
	case "crypto_luks":
		// Listed so the user can see it, but mounting will fail until the
		// container has been unlocked with cryptsetup.
		return true
	default:
		return true
	}
}

func (d Disk) isUSB() bool {
	return strings.EqualFold(d.Transport, "usb") || d.Removable
}

// usagePercent returns how full the filesystem at mountpoint is, or -1.
func usagePercent(mountpoint string) int {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(mountpoint, &stat); err != nil {
		return -1
	}
	if stat.Blocks == 0 {
		return -1
	}
	used := stat.Blocks - stat.Bavail
	return int(used * 100 / stat.Blocks)
}

// humanSize formats a byte count the way lsblk does.
func humanSize(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for n/div >= unit && exp < 6 {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
