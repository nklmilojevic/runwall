package state

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nklmilojevic/runwall/internal/cli/config"
	"github.com/nklmilojevic/runwall/internal/cli/ghclient"
)

func TestDiskCacheRoundTripAndExpiry(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	c := NewDiskCache(t.TempDir())
	c.Now = func() time.Time { return now }

	entry := CacheEntry{
		SavedAt:    now,
		FilterName: "Reviewing",
		Kind:       config.FilterKindPRs,
		PRs:        []ghclient.PR{{Repo: "acme/api", Number: 7, Title: "Test"}},
	}
	if err := c.Save(entry); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(c.filePath("Reviewing"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("cache file mode = %04o, want 0600", info.Mode().Perm())
	}

	got, ok := c.Load("Reviewing", config.FilterKindPRs)
	if !ok || len(got.PRs) != 1 || got.PRs[0].Number != 7 {
		t.Fatalf("Load got ok=%v entry=%+v", ok, got)
	}

	// Expire after 8 days.
	c.Now = func() time.Time { return now.Add(8 * 24 * time.Hour) }
	if _, ok := c.Load("Reviewing", config.FilterKindPRs); ok {
		t.Fatal("expected cache entry older than 7 days to be ignored")
	}
}

func TestDiffPRsAndActivityMovePairing(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	p1 := ghclient.PR{Repo: "acme/api", Number: 10, Title: "Feature", State: "OPEN", ChecksState: "PENDING", CommentCount: 1}
	p1Next := p1
	p1Next.Approvers = []string{"grace"}
	p1Next.ReviewDecision = "APPROVED"
	p1Next.CommentCount = 2
	p1Next.ChecksState = "SUCCESS"

	// Departure suppressed when hitCap=true.
	gone := ghclient.PR{Repo: "acme/api", Number: 11, Title: "Gone", State: "OPEN"}
	evs := DiffPRs("Reviewing", []ghclient.PR{p1, gone}, []ghclient.PR{p1Next}, false, true, now)
	for _, e := range evs {
		if e.Kind == EventLeft {
			t.Fatalf("should not emit EventLeft when hitCap=true: %+v", e)
		}
	}
	if len(evs) != 3 { // approval, comment, terminal ci
		t.Fatalf("expected 3 events (approval, comment, ci), got %d: %+v", len(evs), evs)
	}

	// Move pairing across tabs within 15 minutes.
	af := LoadActivityFeed(t.TempDir())
	af.Now = func() time.Time { return now }
	left := DiffPRs("Reviewing", []ghclient.PR{gone}, nil, false, false, now)
	af.Record(left)
	arrived := DiffPRs("Assigned", nil, []ghclient.PR{gone}, false, false, now.Add(2*time.Minute))
	af.Record(arrived)

	if len(af.Entries) != 1 || af.Entries[0].Kind != EventMoved {
		t.Fatalf("expected paired EventMoved, got %+v", af.Entries)
	}
}

func TestNotifierSummaryDedupAndShellQuoting(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	n := NewNotifier()
	cfg := config.Default().Notifications
	cfg.OnlyWhenUnfocused = true

	evs := []ActivityEvent{
		{At: now, Kind: EventNewPR, ItemKey: "a/b#1", Detail: "new", Title: "One"},
		{At: now, Kind: EventNewPR, ItemKey: "a/b#2", Detail: "new", Title: "Two"},
		{At: now, Kind: EventNewPR, ItemKey: "a/b#3", Detail: "new", Title: "Three"},
		{At: now, Kind: EventNewPR, ItemKey: "a/b#4", Detail: "new", Title: "Four"},
	}

	// Suppressed while focused.
	if got := n.Prepare(cfg, true, true, true, evs, now); len(got) != 0 {
		t.Fatalf("expected suppression while focused, got %+v", got)
	}

	// Unfocused: >3 events collapse into 1 summary.
	got := n.Prepare(cfg, true, false, true, evs, now)
	if len(got) != 1 || !strings.Contains(got[0].Body, "4 updates") {
		t.Fatalf("expected 1 collapsed summary, got %+v", got)
	}

	// Same events again are deduplicated.
	if dup := n.Prepare(cfg, true, false, true, evs, now.Add(time.Minute)); len(dup) != 0 {
		t.Fatalf("expected dedup, got %+v", dup)
	}

	// ShellQuote neutralizes shell metacharacters.
	quoted := ShellQuote("$(rm -rf /) 'hi'")
	if quoted != `'$(rm -rf /) '\''hi'\'''` {
		t.Fatalf("unexpected ShellQuote output: %s", quoted)
	}

	seq := TerminalSequence("osc9", true, got)
	if !strings.Contains(seq, "\x1b]9;") || !strings.HasSuffix(seq, "\a") {
		t.Fatalf("unexpected OSC9 sequence: %q", seq)
	}
}
