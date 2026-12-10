package main

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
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
	path string // partition (or disk, for eject) path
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
	backend Backend
	rows    []Partition
	cursor  int
	showAll bool
	help    bool
	width   int
	height  int

	status    string
	statusLvl statusLevel
	confirm   *confirmState
	busy      bool
	spinner   int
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
	return scanTick()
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
		if !m.busy {
			return m, nil
		}
		m.spinner++
		return m, spinnerTick()

	case scanMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
			m.statusLvl = lvlErr
			return m, nil
		}
		prev := m.selectedPath()
		m.rows = msg.rows
		m.keepSelection(prev)
		if msg.manual {
			m.status = fmt.Sprintf("rescanned: %d filesystem(s)", len(m.rows))
			m.statusLvl = lvlOK
		}
		return m, nil

	case opResultMsg:
		m.busy = false
		if msg.err != nil {
			m.status = msg.err.Error()
			m.statusLvl = lvlErr
			return m, nil
		}
		switch msg.verb {
		case "mount":
			if msg.mp != "" {
				m.status = fmt.Sprintf("mounted %s at %s", msg.path, msg.mp)
			} else {
				m.status = fmt.Sprintf("mounted %s", msg.path)
			}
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

// selectedPath returns the path of the highlighted partition, if any.
func (m model) selectedPath() string {
	if m.cursor >= 0 && m.cursor < len(m.rows) {
		return m.rows[m.cursor].Path
	}
	return ""
}

// keepSelection moves the cursor to the same partition it was on before a
// rescan, so devices appearing or disappearing above it do not move it.
func (m *model) keepSelection(prev string) {
	if prev != "" {
		for i, p := range m.rows {
			if p.Path == prev {
				m.cursor = i
				return
			}
		}
	}
	if m.cursor >= len(m.rows) {
		m.cursor = max(0, len(m.rows)-1)
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

func (m model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// Confirmation dialog takes priority.
	if m.confirm != nil {
		switch msg.Code {
		case 'y', 'Y':
			c := m.confirm
			m.confirm = nil
			data := m.rows
			return m.beginOp(doOp(m.backend, c.part, c.verb, data))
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

	// While an operation is in flight only quitting is allowed.
	if m.busy {
		if msg.Code == 'q' || msg.Code == tea.KeyEscape {
			return m, tea.Quit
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
		if !m.backend.CanEject() {
			m.status = "eject is only available with the udisks2 backend"
			m.statusLvl = lvlErr
			return m, nil
		}
		p := m.rows[m.cursor]
		m.confirm = &confirmState{part: p, verb: "eject"}
		m.status = fmt.Sprintf("eject %s? its filesystems will be unmounted first (y/n)", p.DiskPath)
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
	return m.beginOp(doOp(m.backend, m.rows[m.cursor], verb, m.rows))
}

// beginOp marks the model busy and starts both the work and the spinner.
func (m model) beginOp(cmd tea.Cmd) (tea.Model, tea.Cmd) {
	m.busy = true
	m.spinner = 0
	return m, tea.Batch(cmd, spinnerTick())
}

func doOp(b Backend, p Partition, verb string, rows []Partition) tea.Cmd {
	return func() tea.Msg {
		var mp string
		var err error
		resultPath := p.Path
		switch verb {
		case "mount":
			mp, err = b.Mount(p)
		case "unmount":
			err = b.Unmount(p)
		case "eject":
			resultPath = p.DiskPath
			if !b.CanEject() {
				err = fmt.Errorf("eject requires the udisks2 backend")
				break
			}
			// Unmount every mounted filesystem on the disk first; power-off
			// fails while any of them is still in use.
			for _, other := range rows {
				if other.DiskPath != p.DiskPath || len(other.Mountpoints) == 0 {
					continue
				}
				if uerr := b.Unmount(other); uerr != nil {
					return opResultMsg{path: other.Path, verb: verb, err: uerr}
				}
			}
			err = b.Eject(Disk{
				Path:      p.DiskPath,
				Model:     p.DiskModel,
				Size:      p.DiskSize,
				Transport: p.DiskTransport,
			})
		}
		return opResultMsg{path: resultPath, verb: verb, mp: mp, err: err}
	}
}

func scanCmd(showAll, manual bool) tea.Cmd {
	return func() tea.Msg {
		rows, err := listPartitions(!showAll)
		return scanMsg{rows: rows, err: err, manual: manual}
	}
}

// ---------------------------------------------------------------------------
// view
// ---------------------------------------------------------------------------

func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

func (m model) render() string {
	if m.help {
		return m.helpView()
	}

	var b strings.Builder
	mode := "USB only"
	if m.showAll {
		mode = "all disks"
	}
	header := fmt.Sprintf("usbmnt  ·  %s  ·  %s  ·  %d filesystem(s)", m.backend.Name(), mode, len(m.rows))
	b.WriteString(m.clip(stHeader.Render(header)))
	b.WriteString("\n\n")

	if len(m.rows) == 0 {
		b.WriteString(m.clip(stDim.Render("No filesystems found. Plug in a stick or press r to rescan.")))
		b.WriteString("\n")
	} else {
		lines, selected, selectedHeader := m.listLines()
		avail := m.height - 5 // header, blank, blank, status, footer
		if m.height <= 0 {
			avail = len(lines)
		}
		if avail < 1 {
			avail = 1
		}
		if avail > len(lines) {
			avail = len(lines)
		}
		start := 0
		if len(lines) > avail {
			start = selected - avail + 1
			if start < 0 {
				start = 0
			}
			// Keep the selected partition's disk header on screen when it fits.
			if selectedHeader >= 0 && selectedHeader < start && selected-selectedHeader+1 <= avail {
				start = selectedHeader
			}
			if start > len(lines)-avail {
				start = len(lines) - avail
			}
		}
		for _, line := range lines[start : start+avail] {
			b.WriteString(m.clip(line))
			b.WriteString("\n")
		}
	}

	b.WriteString("\n")
	b.WriteString(m.clip(m.statusLine()))
	b.WriteString("\n")
	footer := "? help  ·  q quit"
	if len(m.rows) > 0 {
		footer = fmt.Sprintf("%d/%d  ·  %s", m.cursor+1, len(m.rows), footer)
	}
	b.WriteString(m.clip(stDim.Render(footer)))
	return b.String()
}

// clip shortens a rendered line to the terminal width, keeping ANSI escapes
// intact and marking the cut with an ellipsis.
func (m model) clip(s string) string {
	if m.width <= 0 {
		return s
	}
	return ansi.Truncate(s, m.width, "…")
}

// listLines renders the scrollable body and reports the line indexes of the
// selected partition and of its disk header.
func (m model) listLines() (lines []string, selected, selectedHeader int) {
	selected, selectedHeader = -1, -1
	lastDisk := ""
	cursorDisk := ""
	if m.cursor >= 0 && m.cursor < len(m.rows) {
		cursorDisk = m.rows[m.cursor].DiskPath
	}
	for i, p := range m.rows {
		if p.DiskPath != lastDisk {
			if lastDisk != "" {
				lines = append(lines, "")
			}
			if p.DiskPath == cursorDisk && selectedHeader < 0 {
				selectedHeader = len(lines)
			}
			lines = append(lines, stAccent.Render(fmt.Sprintf("%s  %s  %s", p.DiskPath, humanSize(p.DiskSize), p.DiskModel)))
			lastDisk = p.DiskPath
		}
		if i == m.cursor {
			selected = len(lines)
		}
		lines = append(lines, m.renderRow(i, p))
	}
	return lines, selected, selectedHeader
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
	pct = min(max(pct, 0), 100)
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
		stHelpKey.Render("e") + "      eject disk (confirm with y, udisks2 only)",
		stHelpKey.Render("r") + "      rescan",
		stHelpKey.Render("a") + "      toggle USB-only / all disks",
		stHelpKey.Render("?") + "      this help",
		stHelpKey.Render("q / Esc") + " quit",
		"",
		stDim.Render("Press ? or Esc to close"),
	}
	for i := range lines {
		lines[i] = m.clip(lines[i])
	}
	if m.height > 0 && len(lines) > m.height {
		if m.height > 1 {
			lines = append(lines[:m.height-1], stDim.Render("…"))
		} else {
			lines = lines[:m.height]
		}
	}
	return strings.Join(lines, "\n")
}

// ---------------------------------------------------------------------------
// entry point for the TUI
// ---------------------------------------------------------------------------

func runTUI(backend Backend, initial []Partition, showAll bool) error {
	m := newModel(backend, initial, showAll)
	p := tea.NewProgram(m)
	_, err := p.Run()
	return err
}
