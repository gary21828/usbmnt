# usbmnt

A small terminal UI for mounting and unmounting USB sticks on **Linux**.

usbmnt lists the filesystems on your USB disks, shows which ones are mounted
and where, and mounts or unmounts the selected one with a single keypress. It
also detects when you plug a stick in or pull one out, and can safely power a
stick down ("eject") once its filesystems are unmounted.

## Installation

### From source (recommended)

Requires Go 1.22 or later (the module targets a recent Go). The current module path in `go.mod` is `usbmnt` (a local module). When publishing, change it to a full path such as `github.com/gary21828/usbmnt`.

```sh
git clone <repo-url> usbmnt
cd usbmnt
go build -o usbmnt .
# optional: install to PATH
sudo cp usbmnt /usr/local/bin/
```

Or, once the module path is set to a published repository:

```sh
go install github.com/gary21828/usbmnt@latest
```

### Dependencies

usbmnt relies on standard Linux tools:

- `lsblk` (from util-linux) — always required
- `udisks2` + `udisksctl` — recommended (allows mounting without root)
- `mount` / `umount` — fallback if udisks2 is unavailable (requires root)

On most desktop distributions these are already present.

## Build

```sh
go build -o usbmnt .
```

## Run

```sh
./usbmnt
```

### Privileges

Mounting usually needs special rights. usbmnt picks the best backend it can
find:

- **udisks2** (default on most desktop distros) — mounts and unmounts work
  without root while you are logged in locally.
- **mount(8)/umount(8)** fallback — needs root. If udisks2 is missing and you
  are not root, usbmnt offers to restart itself with `sudo`.

### Dependencies and startup checks

Before the interface starts, usbmnt verifies its environment and fails fast or
warns where it can still help itself:

| Component | Required? | What happens if it is missing or broken |
|---|---|---|
| `lsblk` (util-linux) | always | hard error: `lsblk is required to list block devices …` |
| a TTY | for the TUI | hard error pointing at `--list` for non-interactive use |
| udisks2 (daemon reachable) | recommended | probed at startup with `udisksctl status`; if installed but not responding you get `warning: udisks2 is installed but not responding: <daemon error>` and usbmnt falls back to mount(8) |
| `mount(8)`/`umount(8)` | fallback only | used when udisks2 is absent or broken; needs root, so usbmnt offers a sudo restart (and errors clearly if `sudo` itself is missing) |
| neither backend available | — | hard error: `no way to mount devices: install udisks2 …` |

A very old lsblk without `--json` support produces a parse error that hints at
updating util-linux, and mount failures at runtime carry their own hints
(busy filesystem, polkit denial suggesting sudo, and so on).

### Keys

| Key              | Action                                            |
|------------------|---------------------------------------------------|
| `↑`/`↓` or `k`/`j` | move the selection                              |
| `g` / `G`        | jump to first / last entry                        |
| `Enter`          | mount if unmounted, unmount if mounted            |
| `m` / `u`        | mount / unmount explicitly                        |
| `e`              | eject: unmount all partitions, then power the stick off (asks to confirm) |
| `y` / `n`        | confirm / cancel a pending eject                  |
| `r`              | rescan devices                                    |
| `?`              | show the help overlay                             |
| `a`              | toggle between USB-only and all disks             |
| `q`, `Esc`       | quit                                              |

The list refreshes itself every few seconds, so sticks that are plugged in or
removed show up (or vanish) on their own. Partitions are grouped under their
physical disk (model, capacity, transport), mounted filesystems show a capacity
bar, and a `?` overlay lists every key at a glance.

### Non-interactive listing

```sh
./usbmnt --list          # USB sticks only
./usbmnt --list --all    # every disk
```

```
DEVICE     SIZE       FSTYPE  USED  LABEL       MODEL                      MOUNTED AT
/dev/sdb1  14.9 GiB   vfat    47%   KINGSTON    Kingston DataTraveler 3.0  /run/media/gary/KINGSTON
```

## Behaviour notes

- Filesystems with no type (`swap`, empty partitions, RAID members) are hidden;
  LUKS containers are shown but must be unlocked with `cryptsetup` before they
  can be mounted.
- The raw `mount` backend mounts sticks under `/run/media/<user>/<label>`
  (like udisks does) and adds `uid`/`gid` options on FAT/exFAT/NTFS so the
  files belong to the invoking user instead of root.
- If an unmount fails because the filesystem is busy, the status line tells
  you to close the programs still using the stick.
- `e` (eject) is only available with the udisks2 backend.

## Layout

```
main.go      entry point, CLI flags, environment checks, sudo re-exec
blockdev.go  device discovery via lsblk --json
actions.go   mount/unmount/eject backends (udisks2 and mount(8))
tui.go       Bubble Tea interface
*_test.go    unit tests
```

## Development

```sh
go test ./...
go run .
```

The project uses Bubble Tea for the TUI and has good test coverage for the
device listing and action logic.

## License

This project is licensed under the MIT License — see the [LICENSE](LICENSE) file for details.
