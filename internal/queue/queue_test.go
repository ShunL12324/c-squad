package queue

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "q.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestQueueLifecycle(t *testing.T) {
	s := open(t)
	a, err := s.Add(Task{Prompt: "first", Cwd: "/a"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.Add(Task{Prompt: "second\nmore", Cwd: "/b", Agent: "reviewer"})
	if pos, _ := s.Position(b.ID); pos != 2 {
		t.Fatalf("position of second task = %d, want 2", pos)
	}
	if ok, err := s.Claim(a.ID); !ok || err != nil {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if ok, _ := s.Claim(a.ID); ok {
		t.Fatal("claimed a task twice")
	}
	if pos, _ := s.Position(b.ID); pos != 1 {
		t.Fatalf("position after claim = %d, want 1", pos)
	}
	if err := s.SetSession(a.ID, "abc123"); err != nil {
		t.Fatal(err)
	}
	if err := s.Cancel(a.ID); err == nil || !strings.Contains(err.Error(), "claude stop abc123") {
		t.Fatalf("cancel of launched task: %v", err)
	}
	if err := s.Cancel(b.ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Claim(b.ID); ok {
		t.Fatal("claimed a cancelled task")
	}
	got, _ := s.Get(b.ID)
	if got.State != Cancelled || got.Agent != "reviewer" || got.DisplayName() != "T2 · second" {
		t.Fatalf("task = %+v, name %q", got, got.DisplayName())
	}
	if _, err := s.Get(99); err == nil {
		t.Fatal("found a missing task")
	}
}

func TestParseID(t *testing.T) {
	for in, want := range map[string]int64{"T12": 12, "t3": 3, "7": 7} {
		if got, err := ParseID(in); err != nil || got != want {
			t.Fatalf("ParseID(%q) = %d, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "T", "x1", "T-1", "0"} {
		if _, err := ParseID(bad); err == nil {
			t.Fatalf("ParseID(%q) accepted", bad)
		}
	}
}

func TestSummary(t *testing.T) {
	if got := Summary("\n  hello world  \nnext", 5); got != "hell…" {
		t.Fatalf("Summary = %q", got)
	}
}

func TestFinishAndPrune(t *testing.T) {
	s := open(t)
	a, _ := s.Add(Task{Prompt: "a", Cwd: "/a"})
	b, _ := s.Add(Task{Prompt: "b", Cwd: "/a"})
	if ok, _ := s.Claim(a.ID); !ok {
		t.Fatal("claim")
	}
	if err := s.Finish(b.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(b.ID); got.State != Queued {
		t.Fatalf("finished a queued task: %s", got.State)
	}
	if err := s.Finish(a.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(a.ID)
	if got.State != Finished || got.EndedAt.IsZero() || !got.State.Ended() {
		t.Fatalf("finished task = %+v", got)
	}
	if n, _ := s.Prune(got.EndedAt); n != 0 {
		t.Fatalf("pruned %d tasks that ended at the cutoff", n)
	}
	if n, _ := s.Prune(got.EndedAt.Add(time.Millisecond)); n != 1 {
		t.Fatalf("pruned %d, want 1", n)
	}
	if _, err := s.Get(a.ID); err == nil {
		t.Fatal("pruned task still present")
	}
	if _, err := s.Get(b.ID); err != nil {
		t.Fatal("pruned a queued task")
	}
}

// A burst of processes opening a new database at once must not fail on the
// locks WAL setup and schema creation take. Goroutines in one process do not
// contend the same way, so the test re-executes itself as helper processes.
func TestConcurrentOpen(t *testing.T) {
	if path := os.Getenv("CSQUAD_TEST_OPEN"); path != "" {
		s, err := Open(path)
		if err == nil {
			_, err = s.Add(Task{Prompt: "x", Cwd: "/"})
			_ = s.Close()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "q.db")
	const n = 24
	errs := make(chan error, n)
	for range n {
		go func() {
			cmd := exec.Command(os.Args[0], "-test.run=^TestConcurrentOpen$")
			cmd.Env = append(os.Environ(), "CSQUAD_TEST_OPEN="+path)
			out, err := cmd.CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%w: %s", err, out)
			}
			errs <- err
		}()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if tasks, _ := s.List(""); len(tasks) != n {
		t.Fatalf("%d tasks, want %d", len(tasks), n)
	}
}

func TestDisplayNameKeepsTheLabel(t *testing.T) {
	named := Task{ID: 7, Name: "retry sqlite busy", Prompt: "long prompt"}
	if got := named.DisplayName(); got != "T7 · retry sqlite busy" {
		t.Fatalf("named: %q", got)
	}
	if got := (Task{ID: 8, Prompt: "\n  fix the thing\nmore"}).DisplayName(); got != "T8 · fix the thing" {
		t.Fatalf("unnamed: %q", got)
	}
}
