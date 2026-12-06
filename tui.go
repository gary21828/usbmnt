package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"
)

// ---------------------------------------------------------------------------
// messages
// ---------------------------------------------------------------------------

type scanMsg struct {
	rows   []Partition
	err    error
	manual bool // set when triggered by the user pressing r
}

type scanTickMsg struct{}

type spinnerTickMsg struct{}

type opResultMsg struct {
	path string // partition path
	verb string // mount / unmount / eject
	mp   string // mountpoint (mount only)
	err  error
}

// ---------------------------------------------------------------------------
// styles
// ---------------------------------------------------------------------------

var (
	stHeader  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("213"))
	stAccent  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("213"))
	stDim     = lipgloss.NewStyle().Foreground(lipgloss.Color("243"))
	stOk      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("114"))
	stErr     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("203"))
	stPrompt  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("179"))
	stMounted = lipgloss.NewStyle().Foreground(lipgloss.Color("114"))
	stDev     = lipgloss.NewStyle().Bold(true)
	stCursor  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("213"))
	stSel     = lipgloss.NewStyle().Background(lipgloss.Color("237"))
	stHelpKey = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("213"))

	stUseLow  = lipgloss.NewStyle().Foreground(lipgloss.Color("114"))
	stUseMid  = lipgloss.NewStyle().Foreground(lipgloss.Color("179"))
	stUseHigh = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
)

var spinnerRunes = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// spinnerChar returns frame i of the spinner as a string.
func spinnerChar(i int) string {
	return string(spinnerRunes[i%len(spinnerRunes)])
}

// statusLevel selects how the status line is painted.
type statusLevel int

const (
	lvlInfo statusLevel = iota
	lvlOK
	lvlErr
	lvlPrompt
)

// confirmState is a pending destructive action awaiting user confirmation.
type confirmState struct {
	part Partition
	verb string
}

// ---------------------------------------------------------------------------
// model
// ---------------------------------------------------------------------------

type model struct {
	backend  Backend
	rows     []Partition
	cursor   int
	showAll  bool
	help     bool
	width    int
	height   int

	status     string
	statusLvl  statusLevel
	confirm    *confirmState
	busy       bool
	spinner    int
	lastScan   time.Time
}

func newModel(b Backend, rows []Partition, showAll bool) model {
	return model{
		backend: b,
		rows:    rows,
		showAll: showAll,
		width:   80,
		height:  24,
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(scanTick(), spinnerTick())
}

func scanTick() tea.Cmd {
	return tea.Tick(3*time.Second, func(time.Time) tea.Msg { return scanTickMsg{} })
}

func spinnerTick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return spinnerTickMsg{} })
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case scanTickMsg:
		if !m.busy {
			return m, tea.Batch(scanCmd(m.showAll, false), scanTick())
		}
		return m, scanTick()

	case spinnerTickMsg:
		if m.busy {
			m.spinner++
			return m, spinnerTick()
		}
		return m, nil

	case scanMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
			m.statusLvl = lvlErr
		} else {
			m.rows = msg.rows
			if m.cursor >= len(m.rows) {
				m.cursor = max(0, len(m.rows)-1)
			}
			m.lastScan = time.Now()
			if msg.manual {
				m.status = fmt.Sprintf("rescanned: %d filesystem(s)", len(m.rows))
				m.statusLvl = lvlOK
			}
		}
		return m, nil

	case opResultMsg:
		m.busy = false
		if msg.err != nil {
			m.status = msg.err.Error()
			m.statusLvl = lvlErr
		} else {
			switch msg.verb {
			case "mount":
				m.status = fmt.Sprintf("mounted %s at %s", msg.path, msg.mp)
			case "unmount":
				m.status = fmt.Sprintf("unmounted %s", msg.path)
			case "eject":
				m.status = fmt.Sprintf("ejected %s", msg.path)
			}
			m.statusLvl = lvlOK
			// Trigger an immediate rescan so the UI reflects the change.
			return m, scanCmd(m.showAll, false)
		}
		return m, nil
	}
	return m, nil
}

func (m model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// Confirmation dialog takes priority.
	if m.confirm != nil {
		switch msg.Code {
		case 'y', 'Y':
			c := m.confirm
			m.confirm = nil
			m.busy = true
			return m, doOp(m.backend, c.part, c.verb)
		case 'n', 'N', tea.KeyEscape:
			m.confirm = nil
			m.status = "cancelled"
			m.statusLvl = lvlInfo
			return m, nil
		}
		return m, nil
	}

	if m.help {
		if msg.Code == '?' || msg.Code == tea.KeyEscape || msg.Code == 'q' {
			m.help = false
		}
		return m, nil
	}

	switch msg.Code {
	case 'q', tea.KeyEscape:
		return m, tea.Quit

	case 'j', tea.KeyDown:
		if m.cursor < len(m.rows)-1 {
			m.cursor++
		}
	case 'k', tea.KeyUp:
		if m.cursor > 0 {
			m.cursor--
		}
	case 'g', tea.KeyHome:
		m.cursor = 0
	case 'G', tea.KeyEnd:
		if len(m.rows) > 0 {
			m.cursor = len(m.rows) - 1
		}

	case tea.KeyEnter:
		return m.toggleMount()
	case 'm':
		return m.do("mount")
	case 'u':
		return m.do("unmount")
	case 'e':
		if len(m.rows) == 0 {
			return m, nil
		}
		p := m.rows[m.cursor]
		m.confirm = &confirmState{part: p, verb: "eject"}
		m.status = fmt.Sprintf("eject %s? (y/n)", p.DiskPath)
		m.statusLvl = lvlPrompt
		return m, nil

	case 'r':
		m.status = "rescanning…"
		m.statusLvl = lvlInfo
		return m, scanCmd(m.showAll, true)

	case '?':
		m.help = true
	case 'a':
		m.showAll = !m.showAll
		m.status = "rescanning…"
		m.statusLvl = lvlInfo
		return m, scanCmd(m.showAll, true)
	}
	return m, nil
}

func (m model) toggleMount() (tea.Model, tea.Cmd) {
	if len(m.rows) == 0 || m.busy {
		return m, nil
	}
	p := m.rows[m.cursor]
	if len(p.Mountpoints) > 0 {
		return m.do("unmount")
	}
	return m.do("mount")
}

func (m model) do(verb string) (tea.Model, tea.Cmd) {
	if len(m.rows) == 0 || m.busy {
		return m, nil
	}
	m.busy = true
	return m, doOp(m.backend, m.rows[m.cursor], verb)
}

func doOp(b Backend, p Partition, verb string) tea.Cmd {
	return func() tea.Msg {
		var mp string
		var err error
		switch verb {
		case "mount":
			mp, err = b.Mount(p)
		case "unmount":
			err = b.Unmount(p)
		case "eject":
			// Unmount every partition on the disk first, then power it off.
			for _, other := range allOnDisk(p) {
				if len(other.Mountpoints) > 0 {
					if err = b.Unmount(other); err != nil {
						return opResultMsg{path: p.DiskPath, verb: verb, err: err}
					}
				}
			}
			err = b.Eject(Disk{Path: p.DiskPath})
		}
		return opResultMsg{path: p.Path, verb: verb, mp: mp, err: err}
	}
}

// allOnDisk is a stub here; the real scan supplies the full set.
func allOnDisk(p Partition) []Partition { return []Partition{p} }

func scanCmd(showAll, manual bool) tea.Cmd {
	return func() tea.Msg {
		rows, err := listPartitions(!showAll)
		return scanMsg{rows: rows, err: err, manual: manual}
	}
}

// ---------------------------------------------------------------------------
// view
// ---------------------------------------------------------------------------

func (m model) View() string {
	if m.help {
		return m.helpView()
	}

	var b strings.Builder
	header := fmt.Sprintf("usbmnt  ·  %s  ·  %s", m.backend.Name(), map[bool]string{false: "USB only", true: "all disks"}[m.showAll])
	b.WriteString(stHeader.Render(header) + "\n\n")

	if len(m.rows) == 0 {
		b.WriteString(stDim.Render("No filesystems found. Plug in a stick or press r to rescan.") + "\n")
	} else {
		// Group by disk.
		var lastDisk string
		for i, p := range m.rows {
			if p.DiskPath != lastDisk {
				if lastDisk != "" {
					b.WriteString("\n")
				}
				b.WriteString(stAccent.Render(fmt.Sprintf("%s  %s  %s", p.DiskPath, humanSize(p.DiskSize), p.DiskModel)) + "\n")
				lastDisk = p.DiskPath
			}
			b.WriteString(m.renderRow(i, p) + "\n")
		}
	}

	b.WriteString("\n")
	b.WriteString(m.statusLine())
	b.WriteString("\n" + stDim.Render("? help  ·  q quit"))
	return b.String()
}

func (m model) renderRow(i int, p Partition) string {
	cursor := "  "
	if i == m.cursor {
		cursor = stCursor.Render("> ")
	}
	mounted := "-"
	if len(p.Mountpoints) > 0 {
		mounted = stMounted.Render(p.Mountpoints[0])
	}
	usage := ""
	if p.UsagePct >= 0 {
		usage = usageBar(p.UsagePct)
	}
	line := fmt.Sprintf("%s%s  %s  %-8s  %s  %s",
		cursor, stDev.Render(p.Path), humanSize(p.Size), p.FSType, p.Label, mounted)
	if usage != "" {
		line += "  " + usage
	}
	if i == m.cursor {
		line = stSel.Render(line)
	}
	return line
}

func usageBar(pct int) string {
	const width = 10
	filled := pct * width / 100
	bar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	style := stUseLow
	if pct >= 90 {
		style = stUseHigh
	} else if pct >= 70 {
		style = stUseMid
	}
	return style.Render(fmt.Sprintf("%s %d%%", bar, pct))
}

func (m model) statusLine() string {
	if m.busy {
		return stDim.Render(spinnerChar(m.spinner) + " working…")
	}
	switch m.statusLvl {
	case lvlOK:
		return stOk.Render(m.status)
	case lvlErr:
		return stErr.Render(m.status)
	case lvlPrompt:
		return stPrompt.Render(m.status)
	default:
		if m.status == "" {
			return stDim.Render("↑/↓ move  ·  Enter mount/unmount  ·  e eject  ·  r rescan")
		}
		return stDim.Render(m.status)
	}
}

func (m model) helpView() string {
	lines := []string{
		stHeader.Render("usbmnt — keys"),
		"",
		stHelpKey.Render("↑ / k") + "  move up",
		stHelpKey.Render("↓ / j") + "  move down",
		stHelpKey.Render("g / G") + "  first / last",
		stHelpKey.Render("Enter") + "  mount or unmount",
		stHelpKey.Render("m") + "      mount",
		stHelpKey.Render("u") + "      unmount",
		stHelpKey.Render("e") + "      eject (confirm with y)",
		stHelpKey.Render("r") + "      rescan",
		stHelpKey.Render("a") + "      toggle USB-only / all disks",
		stHelpKey.Render("?") + "      this help",
		stHelpKey.Render("q / Esc") + " quit",
		"",
		stDim.Render("Press ? or Esc to close"),
	}
	return strings.Join(lines, "\n")
}

// ---------------------------------------------------------------------------
// entry point for the TUI
// ---------------------------------------------------------------------------

func runTUI(backend Backend, initial []Partition, showAll bool) error {
	m := newModel(backend, initial, showAll)
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}
