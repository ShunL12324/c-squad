package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ShunL12324/c-squad/internal/claude"
	"github.com/ShunL12324/c-squad/internal/config"
	"github.com/ShunL12324/c-squad/internal/queue"
)

func TestConsoleArgs(t *testing.T) {
	cfg := config.Config{PermissionMode: "bypassPermissions"}
	settings := consoleSettings("/opt/it's/csquad")
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "--settings S --permission-mode bypassPermissions"},
		{[]string{"--model", "opus"}, "--settings S --permission-mode bypassPermissions --model opus"},
		{[]string{"--permission-mode", "plan"}, "--settings S --permission-mode plan"},
		{[]string{"--permission-mode=plan"}, "--settings S --permission-mode=plan"},
		{[]string{"--dangerously-skip-permissions"}, "--settings S --dangerously-skip-permissions"},
		{[]string{"--settings", "x.json"}, "--permission-mode bypassPermissions --settings x.json"},
	} {
		argv := consoleArgs(cfg, "/opt/it's/csquad", c.args)
		if argv[0] != "claude" || argv[1] != "--append-system-prompt" || !strings.HasPrefix(argv[2], "# csquad console") {
			t.Fatalf("%v: argv = %q", c.args, argv)
		}
		got := strings.ReplaceAll(strings.Join(argv[3:], " "), settings, "S")
		if got != c.want {
			t.Fatalf("%v: got %q, want %q", c.args, got, c.want)
		}
	}
	if argv := consoleArgs(config.Config{}, "csquad", nil); len(argv) != 5 {
		t.Fatalf("empty permission mode: %q", argv)
	}
	var parsed struct {
		StatusLine struct {
			Type            string
			Command         string
			RefreshInterval int
		}
	}
	if err := json.Unmarshal([]byte(settings), &parsed); err != nil || parsed.StatusLine.Type != "command" ||
		parsed.StatusLine.Command != `'/opt/it'\''s/csquad' statusline` || parsed.StatusLine.RefreshInterval != statuslineRefresh {
		t.Fatalf("settings %s: %+v %v", settings, parsed, err)
	}
}

func TestSummarize(t *testing.T) {
	now := time.Now()
	old := now.Add(-time.Hour)
	tasks := []queue.Task{
		{ID: 1, Name: "working one", State: queue.Launched, Session: "a", LaunchedAt: old},
		{ID: 2, Name: "blocked", State: queue.Launched, Session: "b", LaunchedAt: old},
		{ID: 3, Name: "finished work", State: queue.Launched, Session: "c", LaunchedAt: old},
		{ID: 4, Name: "a rather long title that is cut", State: queue.Launched, Session: "d", LaunchedAt: old},
		{ID: 5, Name: "gone", State: queue.Launched, Session: "gone", LaunchedAt: old},
		{ID: 6, Name: "just launched", State: queue.Launched, LaunchedAt: now},
		{ID: 7, Name: "bad", State: queue.Failed},
		{ID: 8, Prompt: "修复登录测试\nmore", State: queue.Queued},
		{ID: 10, Name: "closed", State: queue.Finished},
	}
	sessions := map[string]claude.Session{
		"a": {State: claude.StateWorking}, "b": {State: claude.StateBlocked}, "c": {State: claude.StateDone},
		"d": {State: claude.StateBlocked},
	}
	cellsOf := func(width int) [][]string {
		var rows [][]string
		for _, row := range strings.Split(stripANSI(summarize(tasks, sessions, true, now, width)), "\n") {
			rows = append(rows, strings.Split(row, "  ◆")[0:1])
			if displayWidth(row) > width {
				t.Fatalf("width %d: row %q is %d columns", width, row, displayWidth(row))
			}
		}
		return rows
	}
	// Seven open tasks, most urgent first: one column per cell that fits.
	for _, c := range []struct{ width, rows int }{{1000, 1}, {200, 2}, {100, 4}, {60, 7}, {30, 7}} {
		if rows := cellsOf(c.width); len(rows) != c.rows {
			t.Fatalf("width %d: %d rows, want %d", c.width, len(rows), c.rows)
		}
	}
	out := stripANSI(summarize(tasks, sessions, true, now, 60))
	rows := strings.Split(out, "\n")
	order := []string{" T2 ", " T4 ", " T3 ", " T7 ", " T1 ", " T6 ", " T8 "}
	for k, row := range rows {
		if !strings.HasPrefix(row, order[k]) || displayWidth(row) != displayWidth(rows[0]) {
			t.Fatalf("grid not aligned or ordered:\n%s", out)
		}
	}
	// Badges line up in one column.
	badgeCol := func(row string) int {
		i := strings.IndexAny(row, "◆✓✗●◌")
		return displayWidth(row[:i])
	}
	for _, row := range rows[1:] {
		if badgeCol(row) != badgeCol(rows[0]) {
			t.Fatalf("badges not aligned:\n%s", out)
		}
	}
	if !strings.Contains(out, "a rather long title that is cut") && !strings.Contains(out, "…") {
		t.Fatalf("long title neither shown nor cut:\n%s", out)
	}
	if got := stripANSI(summarize(tasks[:1], nil, false, now, 100)); got != " T1 working one  ? unknown " {
		t.Fatalf("unknown state: %q", got)
	}
	if got := summarize(tasks[8:], sessions, true, now, 100); got != "" {
		t.Fatalf("nothing open: %q", got)
	}
}

func stripANSI(s string) string { return ansiCode.ReplaceAllString(s, "") }
