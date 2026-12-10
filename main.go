// usbmnt is a small terminal UI for mounting and unmounting USB sticks on
// Linux. It lists the filesystems found on USB disks and lets you mount,
// unmount or safely eject them with a single keypress.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"text/tabwriter"

	"golang.org/x/term"
)

const version = "1.0.0"

func main() {
	var showAll, list, ver bool
	flag.BoolVar(&showAll, "a", false, "start by listing all disks, not just USB ones")
	flag.BoolVar(&showAll, "all", false, "start by listing all disks, not just USB ones")
	flag.BoolVar(&list, "l", false, "print the device table to stdout and exit")
	flag.BoolVar(&list, "list", false, "print the device table to stdout and exit")
	flag.BoolVar(&ver, "V", false, "print version and exit")
	flag.BoolVar(&ver, "version", false, "print version and exit")
	flag.Parse()

	if ver {
		fmt.Println("usbmnt", version)
		return
	}

	rows, err := listPartitions(!showAll)
	if err != nil {
		fmt.Fprintln(os.Stderr, "usbmnt:", err)
		os.Exit(1)
	}

	// --list only needs lsblk, not a working mount backend.
	if list {
		printTable(rows)
		return
	}

	backend, err := checkEnvironment(func(msg string) {
		fmt.Fprintln(os.Stderr, "usbmnt: warning:", msg)
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "usbmnt:", err)
		os.Exit(1)
	}

	// The raw mount/umount backend needs root; offer to restart with sudo.
	if backend.NeedsRoot() && os.Geteuid() != 0 {
		reexecWithSudo()
	}

	// The interface needs a terminal; --list above works without one.
	if !isInteractive() {
		fmt.Fprintln(os.Stderr, "usbmnt: no terminal attached — the interface needs a TTY; use --list for non-interactive output")
		os.Exit(1)
	}

	if err := runTUI(backend, rows, showAll); err != nil {
		fmt.Fprintln(os.Stderr, "usbmnt:", err)
		os.Exit(1)
	}
}

// printTable renders the --list output as a plain table.
func printTable(rows []Partition) {
	if len(rows) == 0 {
		fmt.Println("no filesystems found")
		return
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "DEVICE\tSIZE\tFSTYPE\tUSED\tLABEL\tMODEL\tMOUNTED AT")
	for _, p := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			p.Path, humanSize(p.Size), p.FSType, pctOrDash(p.UsagePct), p.Label, p.DiskModel,
			joinOr(p.Mountpoints, "-"))
	}
	if err := w.Flush(); err != nil {
		fmt.Fprintln(os.Stderr, "usbmnt: writing table:", err)
	}
}

func pctOrDash(pct int) string {
	if pct < 0 {
		return "-"
	}
	return fmt.Sprintf("%d%%", pct)
}

func joinOr(list []string, empty string) string {
	if len(list) == 0 {
		return empty
	}
	return strings.Join(list, ", ")
}

// reexecWithSudo replaces the process with `sudo usbmnt` when the raw mount
// backend is selected and we are not root yet.
func reexecWithSudo() {
	if !isInteractive() {
		fmt.Fprintln(os.Stderr, "usbmnt: mounting requires root privileges (udisks2 not installed); re-run with sudo")
		os.Exit(1)
	}
	fmt.Println("usbmnt needs root privileges to mount and unmount (udisks2 is not installed).")
	fmt.Print("Press Enter to restart with sudo, or Ctrl+C to cancel: ")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')

	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	sudo, err := exec.LookPath("sudo")
	if err != nil {
		fmt.Fprintln(os.Stderr, "usbmnt: sudo not found:", err)
		os.Exit(1)
	}
	argv := append([]string{"sudo", "--preserve-env=TERM", "--", exe}, os.Args[1:]...)
	if err := syscall.Exec(sudo, argv, os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, "usbmnt: could not restart with sudo:", err)
		os.Exit(1)
	}
}

// isInteractive reports whether usbmnt can drive a terminal: either stdin is
// a terminal, or a controlling terminal (/dev/tty) is available — which is
// how the TUI library acquires input when stdin is redirected.
func isInteractive() bool {
	if os.Getenv("TERM") == "" {
		return false
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return true
	}
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}
