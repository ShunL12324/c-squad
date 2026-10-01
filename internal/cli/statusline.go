package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ShunL12324/c-squad/internal/claude"
	"github.com/ShunL12324/c-squad/internal/paths"
	"github.com/ShunL12324/c-squad/internal/queue"
)

// statuslineRefresh is how often the console's status line re-runs, in
// seconds, so task state stays current while the console is idle.
const statuslineRefresh = 5

func statuslineCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "statusline",
		Short: "Print the task summary shown in the console's status line",
		Long: "Print the user's own Claude Code status line, then every open task with its\n" +
			"state, those that need input first. The console runs it every few seconds.\n" +
			"Prints nothing for the queue when no task is open.",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			markExecuted(c)
			input, _ := io.ReadAll(io.LimitReader(c.InOrStdin(), 1<<20))
			out := c.OutOrStdout()
			userStatusLine(c.Context(), input, out)
			// A status line must never fail loudly; show what is known.
			if line := queueSummary(c.Context(), time.Now()); line != "" {
				_, _ = fmt.Fprintln(out, line)
			}
			return nil
		},
	}
}

// consoleSettings returns the --settings value that gives the console the
// csquad status line.
func consoleSettings(exe string) string {
	data, _ := json.Marshal(map[string]any{"statusLine": map[string]any{
		"type":            "command",
		"command":         shellQuote(exe) + " statusline",
		"refreshInterval": statuslineRefresh,
	}})
	return string(data)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// userStatusLine runs the status line command from the user's Claude Code
// settings with the same input, so the console keeps it.
func userStatusLine(ctx context.Context, input []byte, out io.Writer) {
	home, err := paths.ClaudeHome()
	if err != nil {
		return
	}
	data, err := os.ReadFile(filepath.Join(home, "settings.json"))
	if err != nil {
		return
	}
	var settings struct {
		StatusLine struct {
			Type    string `json:"type"`
			Command string `json:"command"`
		} `json:"statusLine"`
	}
	if json.Unmarshal(data, &settings) != nil || settings.StatusLine.Type != "command" ||
		settings.StatusLine.Command == "" || strings.Contains(settings.StatusLine.Command, "csquad statusline") {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", settings.StatusLine.Command)
	cmd.Stdin = bytes.NewReader(input)
	text, err := cmd.Output()
	if err != nil && len(text) == 0 {
		return
	}
	if text = bytes.TrimRight(text, "\n"); len(text) > 0 {
		_, _ = fmt.Fprintf(out, "%s\n", text)
	}
}

// Catppuccin Mocha colours, matching common Claude Code status lines.
const (
	reset    = "\x1b[0m"
	bold     = "\x1b[1m"
	chipBg   = "\x1b[48;2;49;50;68m"    // surface0
	idFg     = "\x1b[38;2;205;214;244m" // text
	titleFg  = "\x1b[38;2;166;173;200m" // subtext0
	darkFg   = "\x1b[38;2;17;17;27m"    // crust
	mutedFg  = "\x1b[38;2;127;132;156m" // overlay1
	badgeBg  = "\x1b[48;2;69;71;90m"    // surface1
	yellowBg = "\x1b[48;2;249;226;175m"
	greenBg  = "\x1b[48;2;166;227;161m"
	redBg    = "\x1b[48;2;243;139;168m"
	blueFg   = "\x1b[38;2;137;180;250m"
)

// status is one task's place in the status line; lower ranks come first.
type status struct {
	rank  int
	badge string
}

var (
	needsInput = status{0, yellowBg + darkFg + bold + " ◆ needs input "}
	done       = status{1, greenBg + darkFg + bold + " ✓ done "}
	failed     = status{2, redBg + darkFg + bold + " ✗ failed "}
	working    = status{3, badgeBg + blueFg + " ● working "}
	starting   = status{3, badgeBg + blueFg + " ◌ starting "}
	unknown    = status{4, badgeBg + mutedFg + " ? unknown "}
	waiting    = status{5, badgeBg + mutedFg + " ◌ queued "}
)

// titleWidth caps a title so a single long one does not widen every cell.
const titleWidth = 28

// queueSummary renders open tasks across every project as a grid of chips,
// most urgent first, as many columns as the terminal width allows.
func queueSummary(ctx context.Context, now time.Time) string {
	store, _, err := openStore()
	if err != nil {
		return ""
	}
	defer func() { _ = store.Close() }()
	tasks, err := store.List("")
	if err != nil {
		return ""
	}
	sessions, sessErr := claude.Sessions(ctx)
	width, _ := strconv.Atoi(os.Getenv("COLUMNS"))
	return summarize(tasks, sessions, sessErr == nil, now, width)
}

type chip struct {
	status
	label, title, badge string
}

// summarize lays out one chip per open task in a grid: every cell is as wide
// as the widest chip, and the terminal width decides the number of columns.
// Rows are unlimited; Claude Code cuts what does not fit the terminal height,
// and the most urgent tasks come first.
func summarize(tasks []queue.Task, sessions map[string]claude.Session, known bool, now time.Time, width int) string {
	if width <= 0 {
		width = 120
	}
	var chips []chip
	labelW, titleW, badgeW := 0, 0, 0
	for _, t := range tasks {
		st, ok := taskStatus(t, sessions, known, now)
		if !ok {
			continue
		}
		badge := ansiCode.ReplaceAllString(st.badge, "")
		c := chip{status: st, label: " " + t.Label() + " ", title: t.Title(200), badge: badge}
		labelW = max(labelW, displayWidth(c.label))
		titleW = max(titleW, min(displayWidth(c.title)+1, titleWidth))
		badgeW = max(badgeW, displayWidth(badge))
		chips = append(chips, c)
	}
	if len(chips) == 0 {
		return ""
	}
	slices.SortStableFunc(chips, func(a, b chip) int { return a.rank - b.rank })
	// Titles give way when even one cell is wider than the terminal.
	titleW = max(0, min(titleW, width-labelW-badgeW))
	const gap = 2
	cell := labelW + titleW + badgeW
	cols := max(1, (width+gap)/(cell+gap))
	var rows []string
	for start := 0; start < len(chips); start += cols {
		var cells []string
		for _, c := range chips[start:min(start+cols, len(chips))] {
			title := truncate(c.title, titleW-1)
			cells = append(cells, chipBg+idFg+bold+pad(c.label, labelW)+reset+
				chipBg+titleFg+pad(title, titleW)+
				c.status.badge+pad("", badgeW-displayWidth(c.badge))+reset)
		}
		rows = append(rows, strings.Join(cells, strings.Repeat(" ", gap)))
	}
	return strings.Join(rows, "\n")
}

// pad right-pads s with spaces to w terminal columns.
func pad(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-displayWidth(s)))
}

// taskStatus reports how an open task shows; ok is false for ended tasks.
func taskStatus(t queue.Task, sessions map[string]claude.Session, known bool, now time.Time) (status, bool) {
	switch t.State {
	case queue.Queued:
		return waiting, true
	case queue.Failed:
		return failed, true
	case queue.Launched:
	default:
		return status{}, false
	}
	s, ok := sessions[t.Session]
	switch {
	case !known:
		return unknown, true
	case !ok && (t.Session == "" || now.Sub(t.LaunchedAt) < time.Minute):
		return starting, true
	case !ok:
		return status{}, false // removed outside csquad; ls marks it finished
	case s.State == claude.StateBlocked:
		return needsInput, true
	case s.Active():
		return working, true
	case s.State == "failed":
		return failed, true
	default:
		return done, true
	}
}

var ansiCode = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// truncate cuts s to at most max terminal columns.
func truncate(s string, max int) string {
	if max <= 1 {
		return ""
	}
	if displayWidth(s) <= max {
		return s
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		if w+runeWidth(r) > max-1 {
			break
		}
		b.WriteRune(r)
		w += runeWidth(r)
	}
	return b.String() + "…"
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}

// runeWidth approximates terminal columns: East Asian wide characters take
// two.
func runeWidth(r rune) int {
	switch {
	case r >= 0x1100 && r <= 0x115f, r >= 0x2e80 && r <= 0xa4cf, r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff, r >= 0xfe30 && r <= 0xfe4f, r >= 0xff00 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6, r >= 0x1f300 && r <= 0x1faff, r >= 0x20000 && r <= 0x3fffd:
		return 2
	}
	return 1
}
