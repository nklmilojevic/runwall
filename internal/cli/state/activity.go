package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nklmilojevic/runwall/internal/cli/ghclient"
)

const (
	maxActivityEntries = 500
	maxActivityAge     = 7 * 24 * time.Hour
	movePairWindow     = 15 * time.Minute
	dedupWindow        = 10 * time.Minute
)

// EventKind classifies an entry in the activity feed and notification stream.
type EventKind string

const (
	EventNewPR      EventKind = "new_pr"
	EventMoved      EventKind = "moved"
	EventLeft       EventKind = "left"
	EventApproval   EventKind = "approval"
	EventComment    EventKind = "comment"
	EventCIChange   EventKind = "ci_change"
	EventMerged     EventKind = "merged"
	EventClosed     EventKind = "closed"
	EventRunFailure EventKind = "run_failure"
)

// ActivityEvent records one meaningful change seen during a refresh.
type ActivityEvent struct {
	At         time.Time `json:"at"`
	Kind       EventKind `json:"kind"`
	FilterName string    `json:"filter_name"`
	FromFilter string    `json:"from_filter,omitempty"`
	ItemKey    string    `json:"item_key"` // repo#number or repo#runID
	Repo       string    `json:"repo"`
	Number     int       `json:"number,omitempty"`
	RunID      int64     `json:"run_id,omitempty"`
	Title      string    `json:"title"`
	Detail     string    `json:"detail"`
	URL        string    `json:"url"`
}

// ActivityFeed persists recent activity events across sessions and tracks unread items.
type ActivityFeed struct {
	Path    string
	Now     func() time.Time
	Entries []ActivityEvent
	Unread  int
}

// LoadActivityFeed loads up to 500 recent events from stateDir/activity.json.
func LoadActivityFeed(stateDir string) *ActivityFeed {
	af := &ActivityFeed{Now: time.Now}
	if stateDir != "" {
		af.Path = filepath.Join(stateDir, "activity.json")
	}
	if af.Path == "" {
		return af
	}
	data, err := os.ReadFile(af.Path)
	if err != nil {
		return af
	}
	var entries []ActivityEvent
	if err := json.Unmarshal(data, &entries); err == nil {
		af.Entries = entries
		af.prune()
	}
	return af
}

// MarkRead resets the unread badge counter.
func (a *ActivityFeed) MarkRead() {
	a.Unread = 0
}

// Record merges newly detected events into the feed, pairing departures/arrivals across tabs
// into move events and deduplicating overlapping-tab changes. Returns the events actually added.
func (a *ActivityFeed) Record(events []ActivityEvent) []ActivityEvent {
	if len(events) == 0 {
		return nil
	}
	var added []ActivityEvent
	for _, ev := range events {
		if a.tryPairMove(ev) {
			a.Unread++
			added = append(added, ev)
			continue
		}
		if a.isDuplicate(ev) {
			continue
		}
		a.Entries = append([]ActivityEvent{ev}, a.Entries...)
		a.Unread++
		added = append(added, ev)
	}
	a.prune()
	_ = a.Save()
	return added
}

func (a *ActivityFeed) tryPairMove(ev ActivityEvent) bool {
	if ev.Kind != EventNewPR && ev.Kind != EventLeft {
		return false
	}
	for i := range a.Entries {
		cur := &a.Entries[i]
		if ev.At.Sub(cur.At) > movePairWindow {
			break
		}
		if cur.ItemKey != ev.ItemKey || cur.FilterName == ev.FilterName {
			continue
		}
		if ev.Kind == EventNewPR && cur.Kind == EventLeft {
			cur.Kind = EventMoved
			cur.FromFilter = cur.FilterName
			cur.FilterName = ev.FilterName
			cur.At = ev.At
			cur.Detail = fmt.Sprintf("moved from %s to %s", cur.FromFilter, cur.FilterName)
			return true
		}
		if ev.Kind == EventLeft && cur.Kind == EventNewPR {
			cur.Kind = EventMoved
			cur.FromFilter = ev.FilterName
			cur.Detail = fmt.Sprintf("moved from %s to %s", cur.FromFilter, cur.FilterName)
			return true
		}
	}
	return false
}

func (a *ActivityFeed) isDuplicate(ev ActivityEvent) bool {
	if ev.Kind == EventNewPR || ev.Kind == EventLeft || ev.Kind == EventMoved {
		return false
	}
	for _, cur := range a.Entries {
		if ev.At.Sub(cur.At) > dedupWindow {
			break
		}
		if cur.ItemKey == ev.ItemKey && cur.Kind == ev.Kind && cur.Detail == ev.Detail {
			return true
		}
	}
	return false
}

func (a *ActivityFeed) prune() {
	cutoff := a.Now().Add(-maxActivityAge)
	a.Entries = slices.DeleteFunc(a.Entries, func(e ActivityEvent) bool {
		return e.At.Before(cutoff)
	})
	if len(a.Entries) > maxActivityEntries {
		a.Entries = a.Entries[:maxActivityEntries]
	}
}

// Save writes the activity feed to disk with 0600 permissions.
func (a *ActivityFeed) Save() error {
	if a == nil || a.Path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(a.Path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(a.Entries)
	if err != nil {
		return err
	}
	return atomicWriteFile(a.Path, data, 0o600)
}

// DiffPRs compares two snapshots of a PR tab and returns activity events.
// When partial or hitCap is true, departures are suppressed so truncated fetches never emit false "left" events.
func DiffPRs(filterName string, prev, next []ghclient.PR, partial, hitCap bool, now time.Time) []ActivityEvent {
	prevMap := make(map[string]ghclient.PR, len(prev))
	for _, p := range prev {
		prevMap[p.Key()] = p
	}
	nextMap := make(map[string]ghclient.PR, len(next))
	var events []ActivityEvent

	for _, cur := range next {
		nextMap[cur.Key()] = cur
		old, existed := prevMap[cur.Key()]
		if !existed {
			events = append(events, ActivityEvent{
				At: now, Kind: EventNewPR, FilterName: filterName,
				ItemKey: cur.Key(), Repo: cur.Repo, Number: cur.Number,
				Title: cur.Title, Detail: "new in " + filterName, URL: cur.URL,
			})
			continue
		}

		// Approvals: newly added approvers or review decision becoming APPROVED.
		if len(cur.Approvers) > len(old.Approvers) || (cur.ReviewDecision == "APPROVED" && old.ReviewDecision != "APPROVED") {
			who := strings.Join(cur.Approvers, ", ")
			detail := "approved"
			if who != "" {
				detail = "approved by " + who
			}
			events = append(events, ActivityEvent{
				At: now, Kind: EventApproval, FilterName: filterName,
				ItemKey: cur.Key(), Repo: cur.Repo, Number: cur.Number,
				Title: cur.Title, Detail: detail, URL: cur.URL,
			})
		}

		// Comments or unresolved review threads increased.
		if cur.CommentCount > old.CommentCount || cur.UnresolvedThreads > old.UnresolvedThreads {
			delta := (cur.CommentCount - old.CommentCount) + max(0, cur.UnresolvedThreads-old.UnresolvedThreads)
			events = append(events, ActivityEvent{
				At: now, Kind: EventComment, FilterName: filterName,
				ItemKey: cur.Key(), Repo: cur.Repo, Number: cur.Number,
				Title: cur.Title, Detail: fmt.Sprintf("%d new comment(s)", max(1, delta)), URL: cur.URL,
			})
		}

		// Terminal CI transitions only (skip intermediate PENDING/EXPECTED to avoid flooding).
		if cur.ChecksState != old.ChecksState && isTerminalCI(cur.ChecksState) {
			events = append(events, ActivityEvent{
				At: now, Kind: EventCIChange, FilterName: filterName,
				ItemKey: cur.Key(), Repo: cur.Repo, Number: cur.Number,
				Title: cur.Title, Detail: "checks " + strings.ToLower(cur.ChecksState), URL: cur.URL,
			})
		}

		// State transitions to MERGED / CLOSED.
		if cur.State != old.State {
			switch cur.State {
			case "MERGED":
				detail := "merged"
				if cur.MergedBy != "" {
					detail = "merged by " + cur.MergedBy
				}
				events = append(events, ActivityEvent{
					At: now, Kind: EventMerged, FilterName: filterName,
					ItemKey: cur.Key(), Repo: cur.Repo, Number: cur.Number,
					Title: cur.Title, Detail: detail, URL: cur.URL,
				})
			case "CLOSED":
				events = append(events, ActivityEvent{
					At: now, Kind: EventClosed, FilterName: filterName,
					ItemKey: cur.Key(), Repo: cur.Repo, Number: cur.Number,
					Title: cur.Title, Detail: "closed", URL: cur.URL,
				})
			}
		}
	}

	if !partial && !hitCap {
		for _, old := range prev {
			if _, still := nextMap[old.Key()]; !still {
				events = append(events, ActivityEvent{
					At: now, Kind: EventLeft, FilterName: filterName,
					ItemKey: old.Key(), Repo: old.Repo, Number: old.Number,
					Title: old.Title, Detail: "left " + filterName, URL: old.URL,
				})
			}
		}
	}
	return events
}

func isTerminalCI(st string) bool {
	return st == "SUCCESS" || st == "FAILURE" || st == "ERROR"
}

// DiffRuns detects newly failed workflow runs between two snapshots of a Runs tab.
func DiffRuns(filterName string, prev, next []ghclient.Run, now time.Time) []ActivityEvent {
	prevMap := make(map[int64]ghclient.Run, len(prev))
	for _, r := range prev {
		prevMap[r.ID] = r
	}
	var events []ActivityEvent
	for _, cur := range next {
		if !cur.IsFailed() {
			continue
		}
		if old, ok := prevMap[cur.ID]; ok && old.IsFailed() {
			continue
		}
		events = append(events, ActivityEvent{
			At: now, Kind: EventRunFailure, FilterName: filterName,
			ItemKey: cur.Key(), Repo: cur.Repo, RunID: cur.ID,
			Title:  fmt.Sprintf("%s #%d (%s)", cur.WorkflowName, cur.RunNumber, cur.HeadBranch),
			Detail: "workflow " + cur.Conclusion,
			URL:    cur.HTMLURL,
		})
	}
	return events
}
