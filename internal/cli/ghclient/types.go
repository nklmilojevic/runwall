// Package ghclient fetches pull requests, discussions, Actions runs, and job logs
// from GitHub (or built-in demo data) and performs guarded write actions.
package ghclient

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nklmilojevic/runwall/internal/cli/config"
	"github.com/nklmilojevic/runwall/internal/pulls"
)

// RateInfo captures the latest GitHub API rate-limit header values.
type RateInfo struct {
	Remaining int       `json:"remaining"`
	Limit     int       `json:"limit"`
	Reset     time.Time `json:"reset"`
}

// ViewerInfo identifies the authenticated GitHub user.
type ViewerInfo struct {
	Login     string   `json:"login"`
	Name      string   `json:"name"`
	RateLimit RateInfo `json:"rate_limit"`
}

// PR is a pull request with mergeability, reviews, checks, discussions, and kritika score.
type PR struct {
	Owner    string `json:"owner"`
	RepoName string `json:"repo_name"`
	Repo     string `json:"repo"` // owner/name
	RepoURL  string `json:"repo_url"`
	NodeID   string `json:"node_id"`
	Number   int    `json:"number"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	State    string `json:"state"` // OPEN, MERGED, CLOSED
	Draft    bool   `json:"draft"`

	Author    string `json:"author"`
	AuthorBot bool   `json:"author_bot"`
	MergedBy  string `json:"merged_by,omitempty"`

	HeadRef string `json:"head_ref"`
	BaseRef string `json:"base_ref"`
	HeadSHA string `json:"head_sha"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	MergedAt  time.Time `json:"merged_at,omitempty"`
	ClosedAt  time.Time `json:"closed_at,omitempty"`

	Additions    int `json:"additions"`
	Deletions    int `json:"deletions"`
	ChangedFiles int `json:"changed_files"`

	Mergeable      string `json:"mergeable"`       // MERGEABLE, CONFLICTING, UNKNOWN
	MergeState     string `json:"merge_state"`     // CLEAN, BLOCKED, BEHIND, DIRTY, DRAFT, HAS_HOOKS, UNSTABLE, UNKNOWN
	ReviewDecision string `json:"review_decision"` // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED, ""
	ChecksState    string `json:"checks_state"`    // SUCCESS, FAILURE, ERROR, PENDING, EXPECTED, ""

	AutoMerge        bool     `json:"auto_merge"`
	AutoMergeAllowed bool     `json:"auto_merge_allowed"`
	DefaultMethod    string   `json:"default_method"`
	Methods          []string `json:"methods"`
	CanWrite         bool     `json:"can_write"`

	Assignees []string `json:"assignees,omitempty"`
	Reviewers []string `json:"reviewers,omitempty"`
	Approvers []string `json:"approvers,omitempty"`
	Labels    []string `json:"labels,omitempty"`

	CommentCount      int            `json:"comment_count"`
	UnresolvedThreads int            `json:"unresolved_threads"`
	Kritika           *pulls.Kritika `json:"kritika,omitempty"`
}

// Key uniquely identifies a PR across repositories.
func (p PR) Key() string {
	return fmt.Sprintf("%s#%d", p.Repo, p.Number)
}

// IsOpen reports whether the PR is open.
func (p PR) IsOpen() bool {
	return p.State == "" || p.State == "OPEN"
}

// Ready reports whether GitHub would merge the PR right now.
func (p PR) Ready() bool {
	return p.IsOpen() && !p.Draft && p.Mergeable == "MERGEABLE" && (p.MergeState == "CLEAN" || p.MergeState == "HAS_HOOKS")
}

// Selectable reports whether the PR can be selected for merge or auto-merge.
func (p PR) Selectable() bool {
	return p.IsOpen() && !p.Draft && p.CanWrite && p.Mergeable != "CONFLICTING" && p.MergeState != "DIRTY"
}

// KritikaCurrent reports whether kritika reviewed the current head SHA.
func (p PR) KritikaCurrent() bool {
	return p.Kritika != nil && p.Kritika.ReviewedSHA != "" && p.Kritika.ReviewedSHA == p.HeadSHA
}

// KritikaPass reports whether kritika gave the current head 5/5.
func (p PR) KritikaPass() bool {
	return p.Kritika != nil && p.Kritika.Score == 5 && p.KritikaCurrent()
}

// StatusLabel returns a short human-readable merge readiness label.
func (p PR) StatusLabel() string {
	switch p.State {
	case "MERGED":
		return "Merged"
	case "CLOSED":
		return "Closed"
	}
	switch {
	case p.Draft:
		return "Draft"
	case p.Mergeable == "CONFLICTING" || p.MergeState == "DIRTY":
		return "Conflicts"
	case p.ChecksState == "FAILURE" || p.ChecksState == "ERROR":
		return "Failing"
	case p.ReviewDecision == "CHANGES_REQUESTED":
		return "Changes"
	case p.ChecksState == "PENDING" || p.ChecksState == "EXPECTED":
		return "Running"
	case p.MergeState == "BEHIND":
		return "Behind"
	case p.MergeState == "BLOCKED" && p.ReviewDecision == "REVIEW_REQUIRED":
		return "Review"
	case p.MergeState == "BLOCKED":
		return "Blocked"
	case p.MergeState == "UNSTABLE":
		return "Unstable"
	case p.Ready():
		return "Ready"
	case p.AutoMerge:
		return "Auto"
	default:
		return "Checking"
	}
}

// CISeverity orders check states from most urgent to least urgent for sorting.
func (p PR) CISeverity() int {
	switch p.ChecksState {
	case "FAILURE", "ERROR":
		return 0
	case "PENDING":
		return 1
	case "EXPECTED":
		return 2
	case "SUCCESS":
		return 3
	default:
		return 4
	}
}

// Comment is a PR issue comment or review thread reply.
type Comment struct {
	Author    string    `json:"author"`
	AuthorBot bool      `json:"author_bot"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	URL       string    `json:"url"`
}

// ReviewThread is an inline code-review discussion on a PR.
type ReviewThread struct {
	Path       string    `json:"path"`
	Line       int       `json:"line"`
	IsResolved bool      `json:"is_resolved"`
	IsOutdated bool      `json:"is_outdated"`
	Comments   []Comment `json:"comments"`
}

// PRDetail holds full inspectable data for a single PR.
type PRDetail struct {
	PR
	Body     string          `json:"body"`
	Checks   []pulls.Check   `json:"checks"`
	Comments []Comment       `json:"comments"`
	Threads  []ReviewThread  `json:"threads"`
	Findings []pulls.Finding `json:"findings"`
}

// Run is a GitHub Actions workflow run.
type Run struct {
	ID           int64     `json:"id"`
	Owner        string    `json:"owner"`
	RepoName     string    `json:"repo_name"`
	Repo         string    `json:"repo"`
	WorkflowID   int64     `json:"workflow_id"`
	WorkflowName string    `json:"workflow_name"`
	RunNumber    int       `json:"run_number"`
	RunAttempt   int       `json:"run_attempt"`
	Event        string    `json:"event"`
	HeadBranch   string    `json:"head_branch"`
	HeadSHA      string    `json:"head_sha"`
	Title        string    `json:"title"`
	Actor        string    `json:"actor"`
	ActorBot     bool      `json:"actor_bot"`
	Status       string    `json:"status"`     // queued, in_progress, completed, waiting, requested, pending
	Conclusion   string    `json:"conclusion"` // success, failure, cancelled, skipped, timed_out, neutral, ...
	Stuck        bool      `json:"stuck"`
	CreatedAt    time.Time `json:"created_at"`
	RunStartedAt time.Time `json:"run_started_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	DurationSecs int       `json:"duration_secs"`
	HTMLURL      string    `json:"html_url"`
	RepoURL      string    `json:"repo_url"`
}

// Key uniquely identifies a workflow run.
func (r Run) Key() string {
	return fmt.Sprintf("%s#%d", r.Repo, r.ID)
}

// IsActive reports whether the run has not finished yet.
func (r Run) IsActive() bool {
	return r.Status != "completed"
}

// IsFailed reports whether the run finished with a failure conclusion.
func (r Run) IsFailed() bool {
	if r.Status != "completed" {
		return false
	}
	switch r.Conclusion {
	case "failure", "timed_out", "startup_failure":
		return true
	}
	return false
}

// Severity orders run statuses from most urgent to least urgent.
func (r Run) Severity() int {
	switch {
	case r.IsFailed():
		return 0
	case r.Stuck:
		return 1
	case r.Status == "in_progress":
		return 2
	case r.IsActive():
		return 3
	case r.Conclusion == "cancelled":
		return 4
	case r.Conclusion == "skipped" || r.Conclusion == "neutral":
		return 5
	case r.Conclusion == "success":
		return 6
	default:
		return 7
	}
}

// Step is one step inside a GitHub Actions job.
type Step struct {
	Number      int       `json:"number"`
	Name        string    `json:"name"`
	Status      string    `json:"status"`
	Conclusion  string    `json:"conclusion"`
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
}

// Annotation is a check-run annotation attached to a job.
type Annotation struct {
	Level   string `json:"level"` // failure, warning, notice
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Title   string `json:"title"`
	Message string `json:"message"`
}

// Job is one job inside a workflow run.
type Job struct {
	ID          int64        `json:"id"`
	RunID       int64        `json:"run_id"`
	Name        string       `json:"name"`
	Status      string       `json:"status"`
	Conclusion  string       `json:"conclusion"`
	RunnerName  string       `json:"runner_name"`
	Labels      []string     `json:"labels,omitempty"`
	CreatedAt   time.Time    `json:"created_at"`
	StartedAt   time.Time    `json:"started_at"`
	CompletedAt time.Time    `json:"completed_at"`
	HTMLURL     string       `json:"html_url"`
	CheckRunID  int64        `json:"check_run_id"`
	Steps       []Step       `json:"steps,omitempty"`
	Annotations []Annotation `json:"annotations,omitempty"`
}

// RunDetail holds a workflow run together with its jobs, steps, and annotations.
type RunDetail struct {
	Run
	Jobs []Job `json:"jobs"`
}

// FetchResult is the outcome of refreshing one tab.
type FetchResult struct {
	PRs       []PR     `json:"prs,omitempty"`
	Runs      []Run    `json:"runs,omitempty"`
	Partial   bool     `json:"partial,omitempty"`
	HitCap    bool     `json:"hit_cap,omitempty"`
	Warning   string   `json:"warning,omitempty"`
	RateLimit RateInfo `json:"rate_limit"`
}

// MergeItemResult reports the result of merging or enabling auto-merge on one PR.
type MergeItemResult struct {
	Repo    string
	Number  int
	Title   string
	URL     string
	OK      bool
	Message string
}

// Label returns owner/repo#number.
func (m MergeItemResult) Label() string {
	return fmt.Sprintf("%s#%d", m.Repo, m.Number)
}

// Provider abstracts all GitHub data access and write actions so live and demo modes share the same TUI.
type Provider interface {
	Viewer(ctx context.Context) (ViewerInfo, error)
	FetchPRs(ctx context.Context, filter config.FilterConfig, openCap, closedCap int) (FetchResult, error)
	FetchPRDetail(ctx context.Context, owner, repo string, number int) (PRDetail, error)
	FetchRuns(ctx context.Context, filter config.FilterConfig, extraRepos []string) (FetchResult, error)
	FetchRunDetail(ctx context.Context, owner, repo string, runID int64) (RunDetail, error)
	FetchJobLog(ctx context.Context, owner, repo string, jobID int64) (string, error)
	MergePRs(ctx context.Context, prs []PR, method string, auto bool) []MergeItemResult
	RerunFailedJobs(ctx context.Context, owner, repo string, runID int64) error
	RerunAllJobs(ctx context.Context, owner, repo string, runID int64) error
	RerunJob(ctx context.Context, owner, repo string, jobID int64) error
	CancelRun(ctx context.Context, owner, repo string, runID int64) error
}

// SplitRepo splits "owner/name" into owner and name.
func SplitRepo(full string) (owner, name string, ok bool) {
	owner, name, ok = strings.Cut(full, "/")
	return owner, name, ok && owner != "" && name != ""
}
