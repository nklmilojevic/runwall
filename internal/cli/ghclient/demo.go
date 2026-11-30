package ghclient

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nklmilojevic/runwall/internal/cli/config"
	"github.com/nklmilojevic/runwall/internal/pulls"
)

// DemoProvider serves realistic in-memory PRs, Actions runs, discussions, and job logs
// so users can explore runwall-cli with `--demo` without any GitHub token.
type DemoProvider struct {
	mu       sync.Mutex
	accounts []string
	at       time.Time
	prs      []PR
	runs     []Run
	jobs     map[int64][]Job
	merged   map[string]bool
	auto     map[string]bool
	cancels  map[int64]bool
	reruns   map[int64]int
}

// NewDemoProvider creates a seeded DemoProvider anchored at now.
func NewDemoProvider(now time.Time) *DemoProvider {
	d := &DemoProvider{
		at:      now,
		jobs:    map[int64][]Job{},
		merged:  map[string]bool{},
		auto:    map[string]bool{},
		cancels: map[int64]bool{},
		reruns:  map[int64]int{},
	}
	d.seed()
	return d
}

func (d *DemoProvider) seed() {
	now := d.at
	sha := func(n int) string { return fmt.Sprintf("%040x", 0xc0ffee00+n) }
	mkPR := func(idx int, owner, repo string, num int, title, author string, bot, draft bool,
		head, state, mergeable, mergeState, review, checks string,
		createdAgo, updatedAgo time.Duration, add, del, files int,
		assignees, reviewers, approvers, labels []string, comments, unresolved int,
		kritikaScore int, kritikaStale bool) PR {
		full := owner + "/" + repo
		headSHA := sha(idx)
		var kr *pulls.Kritika
		if kritikaScore > 0 {
			rsha := headSHA
			if kritikaStale {
				rsha = fmt.Sprintf("%040x", 0xdecaf00+idx)
			}
			kr = &pulls.Kritika{
				Score:       kritikaScore,
				ReviewedSHA: rsha,
				URL:         fmt.Sprintf("https://github.com/%s/pull/%d#issuecomment-%d", full, num, 7000+idx),
			}
		}
		pr := PR{
			Owner: owner, RepoName: repo, Repo: full, RepoURL: "https://github.com/" + full,
			NodeID: fmt.Sprintf("PR_demo_%d", idx), Number: num, Title: title,
			URL: fmt.Sprintf("https://github.com/%s/pull/%d", full, num), State: state, Draft: draft,
			Author: author, AuthorBot: bot, HeadRef: head, BaseRef: "main", HeadSHA: headSHA,
			CreatedAt: now.Add(-createdAgo), UpdatedAt: now.Add(-updatedAgo),
			Additions: add, Deletions: del, ChangedFiles: files,
			Mergeable: mergeable, MergeState: mergeState, ReviewDecision: review, ChecksState: checks,
			AutoMergeAllowed: true, DefaultMethod: pulls.MethodSquash,
			Methods: []string{pulls.MethodSquash, pulls.MethodMerge, pulls.MethodRebase}, CanWrite: true,
			Assignees: assignees, Reviewers: reviewers, Approvers: approvers, Labels: labels,
			CommentCount: comments, UnresolvedThreads: unresolved, Kritika: kr,
		}
		if state == "MERGED" {
			pr.MergedAt = now.Add(-updatedAgo)
			pr.MergedBy = "grace"
		}
		if state == "CLOSED" {
			pr.ClosedAt = now.Add(-updatedAgo)
		}
		return pr
	}

	d.prs = []PR{
		mkPR(1, "acme", "checkout", 412, "Cache DNS lookups in the socket pool", "grace", false, false,
			"perf/dns-pool-cache", "OPEN", "MERGEABLE", "CLEAN", "APPROVED", "SUCCESS",
			6*24*time.Hour, 22*time.Minute, 184, 42, 6,
			[]string{"demo"}, []string{"demo", "ada"}, []string{"ada"}, []string{"performance", "backend"}, 5, 0, 5, false),
		mkPR(2, "acme", "infra", 189, "Bump build image to Alpine 3.21", "linus", false, false,
			"chore/alpine-3.21", "OPEN", "MERGEABLE", "BLOCKED", "REVIEW_REQUIRED", "FAILURE",
			2*24*time.Hour, 47*time.Minute, 19, 12, 3,
			[]string{"demo"}, []string{"demo"}, nil, []string{"infra"}, 2, 1, 3, false),
		mkPR(3, "acme", "checkout", 408, "Handle partial refunds and tax recalculation in billing", "ada", false, false,
			"feat/partial-refunds", "OPEN", "MERGEABLE", "BLOCKED", "REVIEW_REQUIRED", "PENDING",
			7*24*time.Hour, 2*time.Hour, 412, 88, 14,
			[]string{"demo"}, []string{"demo", "grace"}, nil, []string{"billing"}, 9, 2, 4, false),
		mkPR(4, "acme", "api", 514, "fix(deps): update module golang.org/x/net to v0.48.0", "renovate", true, false,
			"renovate/golang.org-x-net-0.x", "OPEN", "MERGEABLE", "CLEAN", "APPROVED", "SUCCESS",
			26*time.Hour, 3*time.Hour, 6, 6, 2,
			[]string{"demo"}, []string{"demo"}, []string{"demo"}, []string{"dependencies"}, 1, 0, 5, false),
		mkPR(5, "acme", "web-app", 301, "Speed up e2e shard split", "demo", false, false,
			"perf/e2e-shards", "OPEN", "MERGEABLE", "UNSTABLE", "APPROVED", "PENDING",
			40*time.Minute, 12*time.Minute, 94, 31, 4,
			[]string{"demo"}, []string{"ada"}, []string{"ada"}, []string{"ci"}, 3, 0, 5, true),
		mkPR(6, "acme", "clusters", 88, "Add arm64 node pool", "hubot", false, false,
			"feat/arm64-pool", "OPEN", "CONFLICTING", "DIRTY", "CHANGES_REQUESTED", "FAILURE",
			4*24*time.Hour, 6*time.Hour, 260, 14, 9,
			nil, []string{"demo"}, nil, []string{"k8s", "arm64"}, 6, 2, 2, false),
		mkPR(7, "acme", "checkout", 415, "Rotate signing keys used by the export worker", "demo", false, false,
			"sec/rotate-export-keys", "OPEN", "MERGEABLE", "CLEAN", "APPROVED", "SUCCESS",
			30*time.Hour, 5*time.Hour, 122, 45, 5,
			[]string{"demo"}, []string{"grace"}, []string{"grace"}, []string{"security"}, 4, 0, 5, false),
		mkPR(8, "acme", "catalog", 204, "Draft: cache product lookups in catalog API", "demo", false, true,
			"wip/catalog-cache", "OPEN", "MERGEABLE", "DRAFT", "", "SUCCESS",
			5*24*time.Hour, 19*time.Hour, 310, 22, 8,
			[]string{"demo"}, nil, nil, []string{"wip"}, 2, 1, 0, false),
		mkPR(9, "acme-labs", "sdk-go", 77, "Stream paginated responses cleanly", "demo", false, false,
			"feat/stream-pager", "MERGED", "MERGEABLE", "CLEAN", "APPROVED", "SUCCESS",
			9*24*time.Hour, 26*time.Hour, 215, 73, 7,
			[]string{"demo"}, []string{"grace"}, []string{"grace"}, []string{"sdk"}, 4, 0, 5, false),
		mkPR(10, "acme", "api", 499, "Experiment: gRPC reflection proxy", "demo", false, false,
			"exp/grpc-proxy", "CLOSED", "UNKNOWN", "UNKNOWN", "", "FAILURE",
			14*24*time.Hour, 4*24*time.Hour, 180, 5, 4,
			nil, nil, nil, []string{"experiment"}, 2, 0, 0, false),
	}

	mkRun := func(id int64, owner, repo, wf string, num int, event, branch, title, actor string, bot bool,
		status, conclusion string, stuck bool, ago time.Duration, durSecs int) Run {
		created := now.Add(-ago)
		updated := created.Add(time.Duration(durSecs) * time.Second)
		if status != "completed" {
			updated = now
		}
		full := owner + "/" + repo
		return Run{
			ID: id, Owner: owner, RepoName: repo, Repo: full,
			WorkflowID: id / 100, WorkflowName: wf, RunNumber: num, RunAttempt: 1,
			Event: event, HeadBranch: branch, HeadSHA: sha(int(id % 10)),
			Title: title, Actor: actor, ActorBot: bot,
			Status: status, Conclusion: conclusion, Stuck: stuck,
			CreatedAt: created, RunStartedAt: created, UpdatedAt: updated,
			DurationSecs: durSecs,
			HTMLURL:      fmt.Sprintf("https://github.com/%s/actions/runs/%d", full, id),
			RepoURL:      "https://github.com/" + full,
		}
	}

	d.runs = []Run{
		mkRun(9001, "acme", "checkout", "CI", 1420, "pull_request", "feat/partial-refunds", "Handle partial refunds and tax recalculation", "ada", false, "in_progress", "", false, 3*time.Minute, 180),
		mkRun(9002, "acme", "infra", "Build & Test", 812, "pull_request", "chore/alpine-3.21", "Bump build image to Alpine 3.21", "linus", false, "completed", "failure", false, 18*time.Minute, 145),
		mkRun(9003, "acme", "clusters", "Kubeconform", 441, "pull_request", "feat/arm64-pool", "Add arm64 node pool", "hubot", false, "completed", "failure", false, 35*time.Minute, 92),
		mkRun(9004, "acme", "web-app", "E2E", 2305, "pull_request", "perf/e2e-shards", "Speed up e2e shard split", "demo", false, "queued", "", true, 8*time.Minute, 480),
		mkRun(9005, "acme", "checkout", "CI", 1419, "pull_request", "perf/dns-pool-cache", "Cache DNS lookups in the socket pool", "grace", false, "completed", "success", false, 42*time.Minute, 210),
		mkRun(9006, "acme", "api", "CI", 3102, "push", "main", "Merge pull request #511 from acme/fix-dedupe", "grace", false, "completed", "success", false, 2*time.Hour, 185),
		mkRun(9007, "acme", "api", "Deploy", 912, "push", "main", "Deploy v2.14.0 to production", "renovate[bot]", true, "completed", "success", false, 3*time.Hour, 320),
		mkRun(9008, "acme-labs", "sdk-go", "Test", 609, "push", "main", "Stream paginated responses cleanly", "demo", false, "completed", "cancelled", false, 5*time.Hour, 64),
	}

	for _, r := range d.runs {
		d.jobs[r.ID] = seedDemoJobs(r)
	}
}

func seedDemoJobs(r Run) []Job {
	names := []string{"lint", "test (ubuntu-latest)", "build"}
	jobs := make([]Job, 0, len(names))
	for i, name := range names {
		jid := r.ID*10 + int64(i+1)
		j := Job{
			ID: jid, RunID: r.ID, Name: name,
			RunnerName: fmt.Sprintf("GitHub Actions %d", 100+i),
			Labels:     []string{"ubuntu-latest"},
			CreatedAt:  r.CreatedAt, StartedAt: r.CreatedAt.Add(5 * time.Second),
			HTMLURL:    fmt.Sprintf("%s/job/%d", r.HTMLURL, jid),
			CheckRunID: jid,
		}
		switch r.Status {
		case "completed":
			j.Status = "completed"
			j.Conclusion = "success"
			j.CompletedAt = r.UpdatedAt
			if r.IsFailed() && i == 1 {
				j.Conclusion = "failure"
				j.Annotations = []Annotation{
					{Level: "failure", Path: "internal/importer/import_test.go", Line: 88, Title: "TestImportBatch", Message: "expected 500 subscribers, got 499"},
					{Level: "warning", Path: ".github/workflows/ci.yml", Line: 24, Title: "Deprecation", Message: "Node.js 20 actions are deprecated"},
				}
			} else if r.Conclusion == "cancelled" && i >= 1 {
				j.Conclusion = "cancelled"
			}
		case "queued":
			j.Status = "queued"
			j.StartedAt = time.Time{}
		default:
			if i == 0 {
				j.Status, j.Conclusion, j.CompletedAt = "completed", "success", r.CreatedAt.Add(40*time.Second)
			} else {
				j.Status = "in_progress"
			}
		}
		j.Steps = demoJobSteps(j)
		jobs = append(jobs, j)
	}
	return jobs
}

func demoJobSteps(j Job) []Step {
	if j.Status == "queued" {
		return nil
	}
	names := []string{"Set up job", "Checkout", "Set up Go", "Run tests", "Post Checkout"}
	out := make([]Step, 0, len(names))
	t := j.StartedAt
	for i, name := range names {
		s := Step{Number: i + 1, Name: name}
		switch {
		case j.Status == "completed":
			s.Status, s.Conclusion = "completed", "success"
			if name == "Run tests" && j.Conclusion != "success" {
				s.Conclusion = j.Conclusion
			}
			if i > 3 && j.Conclusion == "failure" {
				s.Conclusion = "skipped"
			}
			s.StartedAt, s.CompletedAt = t, t.Add(time.Duration(6+i*8)*time.Second)
			t = s.CompletedAt
		case i < 3:
			s.Status, s.Conclusion = "completed", "success"
			s.StartedAt, s.CompletedAt = t, t.Add(time.Duration(4+i*5)*time.Second)
			t = s.CompletedAt
		case i == 3:
			s.Status, s.StartedAt = "in_progress", t
		default:
			s.Status = "pending"
		}
		out = append(out, s)
	}
	return out
}

// SetAccounts restricts demo PRs and runs to the given owner logins (empty = all).
func (d *DemoProvider) SetAccounts(accounts []string) {
	d.mu.Lock()
	d.accounts = slices.Clone(accounts)
	d.mu.Unlock()
}

func (d *DemoProvider) allowedOwner(owner string, filterOwners []string) bool {
	if len(filterOwners) > 0 && !containsFold(filterOwners, owner) {
		return false
	}
	if len(d.accounts) > 0 && !containsFold(d.accounts, owner) {
		return false
	}
	return true
}

func (d *DemoProvider) Viewer(_ context.Context) (ViewerInfo, error) {
	return ViewerInfo{
		Login: "demo",
		Name:  "Demo User",
		RateLimit: RateInfo{
			Remaining: 4980,
			Limit:     5000,
			Reset:     d.at.Add(42 * time.Minute),
		},
	}, nil
}

func (d *DemoProvider) FetchPRs(_ context.Context, f config.FilterConfig, openCap, closedCap int) (FetchResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var openPRs, closedPRs []PR
	for _, pr := range d.prs {
		if d.merged[pr.Key()] {
			pr.State = "MERGED"
			pr.MergedAt = d.at
			pr.MergedBy = "demo"
		}
		if d.auto[pr.Key()] {
			pr.AutoMerge = true
		}
		if !d.allowedOwner(pr.Owner, f.Owners) || !demoMatchesScope(pr, f) {
			continue
		}
		if !matchesClientPRFilters(pr, f, "demo", d.at) {
			continue
		}
		switch f.State {
		case "open", "":
			if pr.State != "OPEN" {
				continue
			}
		case "merged":
			if pr.State != "MERGED" {
				continue
			}
		case "closed":
			if pr.State != "CLOSED" {
				continue
			}
		}
		if pr.State == "OPEN" {
			openPRs = append(openPRs, pr)
		} else {
			closedPRs = append(closedPRs, pr)
		}
	}
	if openCap > 0 && len(openPRs) > openCap {
		openPRs = openPRs[:openCap]
	}
	if closedCap > 0 && len(closedPRs) > closedCap {
		closedPRs = closedPRs[:closedCap]
	}
	all := append(openPRs, closedPRs...)
	return FetchResult{
		PRs:       all,
		RateLimit: RateInfo{Remaining: 4980, Limit: 5000, Reset: d.at.Add(42 * time.Minute)},
	}, nil
}

func demoMatchesScope(pr PR, f config.FilterConfig) bool {
	matched := false
	for _, sc := range f.Scopes {
		switch sc {
		case "writable":
			if pr.CanWrite {
				matched = true
			}
		case "review_requested":
			if containsFold(pr.Reviewers, "demo") {
				matched = true
			}
		case "assigned":
			if containsFold(pr.Assignees, "demo") {
				matched = true
			}
		case "authored":
			if strings.EqualFold(pr.Author, "demo") {
				matched = true
			}
		case "involved", "mentions", "search":
			matched = true
		case "org", "user":
			if strings.EqualFold(pr.Owner, f.Path) {
				matched = true
			}
		case "repo":
			if strings.EqualFold(pr.Repo, f.Path) {
				matched = true
			}
		}
	}
	if !matched {
		return false
	}
	if f.Author != "" && !strings.EqualFold(pr.Author, f.Author) {
		return false
	}
	if f.BaseBranch != "" && pr.BaseRef != f.BaseBranch {
		return false
	}
	for _, lbl := range f.Labels {
		if neg, isNeg := strings.CutPrefix(lbl, "!"); isNeg {
			if containsFold(pr.Labels, neg) {
				return false
			}
		} else if !containsFold(pr.Labels, lbl) {
			return false
		}
	}
	return true
}

func (d *DemoProvider) FetchPRDetail(_ context.Context, owner, repo string, number int) (PRDetail, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	full := owner + "/" + repo
	for _, pr := range d.prs {
		if pr.Repo != full || pr.Number != number {
			continue
		}
		if d.merged[pr.Key()] {
			pr.State = "MERGED"
		}
		if d.auto[pr.Key()] {
			pr.AutoMerge = true
		}
		var runID int64
		for _, r := range d.runs {
			if r.Repo == pr.Repo && r.HeadBranch == pr.HeadRef {
				runID = r.ID
				break
			}
		}
		if runID == 0 {
			runID = 9002
		}
		concl, status := "success", "completed"
		switch pr.ChecksState {
		case "FAILURE", "ERROR":
			concl = "failure"
		case "PENDING", "EXPECTED":
			concl, status = "", "in_progress"
		}
		det := PRDetail{
			PR: pr,
			Body: fmt.Sprintf("Summary for **%s** (`%s -> %s`).\n\n- Updates implementation and adds unit tests\n- Verified locally with `just check`",
				pr.Title, pr.HeadRef, pr.BaseRef),
			Checks: []pulls.Check{
				{Name: "test (ubuntu-latest)", Status: status, Conclusion: concl, URL: pr.URL + "/checks", RunID: runID},
				{Name: "lint", Status: "completed", Conclusion: "success", URL: pr.URL + "/checks", RunID: runID},
				{Name: "kritika", Status: "completed", Conclusion: "neutral", Description: "Automated review posted", URL: pr.URL},
			},
			Comments: []Comment{
				{
					Author:    "ada",
					Body:      "Looks clean overall! Left a quick question inline about the edge case when the cache is cold.",
					CreatedAt: d.at.Add(-3 * time.Hour),
					URL:       pr.URL + "#issuecomment-101",
				},
			},
		}
		if pr.Kritika != nil && pr.Kritika.Score < 5 {
			det.Findings = []pulls.Finding{
				{
					Path: "internal/importer/batch.go",
					Line: 88,
					URL:  pr.URL + "#discussion_r1",
					Text: "The batch size is read before config reload finishes, so the first import uses the old size. Read it inside the loop.",
				},
			}
		}
		if pr.UnresolvedThreads > 0 {
			det.Threads = []ReviewThread{
				{
					Path: "internal/importer/batch.go",
					Line: 88,
					Comments: []Comment{
						{
							Author:    "kritikal-github[bot]",
							AuthorBot: true,
							Body:      "The batch size is read before config reload finishes, so the first import uses the old size.",
							CreatedAt: d.at.Add(-90 * time.Minute),
							URL:       pr.URL + "#discussion_r1",
						},
						{
							Author:    pr.Author,
							Body:      "Good catch — moving the lookup inside the loop now.",
							CreatedAt: d.at.Add(-45 * time.Minute),
							URL:       pr.URL + "#discussion_r2",
						},
					},
				},
			}
		}
		return det, nil
	}
	return PRDetail{}, pulls.ErrNotFound
}

func (d *DemoProvider) FetchRuns(_ context.Context, f config.FilterConfig, _ []string) (FetchResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	includeBots := true
	if f.IncludeBots != nil {
		includeBots = *f.IncludeBots
	}
	var out []Run
	for _, r := range d.runs {
		if d.cancels[r.ID] {
			r.Status = "completed"
			r.Conclusion = "cancelled"
			r.Stuck = false
		}
		if n := d.reruns[r.ID]; n > 0 {
			r.RunAttempt = 1 + n
			r.Status = "in_progress"
			r.Conclusion = ""
			r.UpdatedAt = d.at
		}
		if !d.allowedOwner(r.Owner, f.Owners) {
			continue
		}
		if len(f.Repos) > 0 && !containsFold(f.Repos, r.Repo) {
			continue
		}
		if f.Org != "" && !strings.EqualFold(r.Owner, f.Org) {
			continue
		}
		if !matchesRunFilter(r, f, includeBots, "main") {
			continue
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Run) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return FetchResult{
		Runs:      out,
		RateLimit: RateInfo{Remaining: 4980, Limit: 5000, Reset: d.at.Add(42 * time.Minute)},
	}, nil
}

func (d *DemoProvider) FetchRunDetail(_ context.Context, _, _ string, runID int64) (RunDetail, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, r := range d.runs {
		if r.ID == runID {
			if d.cancels[r.ID] {
				r.Status, r.Conclusion, r.Stuck = "completed", "cancelled", false
			}
			if n := d.reruns[r.ID]; n > 0 {
				r.RunAttempt, r.Status, r.Conclusion = 1+n, "in_progress", ""
			}
			return RunDetail{Run: r, Jobs: slices.Clone(d.jobs[r.ID])}, nil
		}
	}
	return RunDetail{}, fmt.Errorf("run %d not found", runID)
}

func (d *DemoProvider) FetchJobLog(_ context.Context, owner, repo string, jobID int64) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "\ufeff2026-11-30T12:00:01.0000000Z ##[group]Run actions/checkout@v4 (%s/%s job %d)\n", owner, repo, jobID)
	b.WriteString("2026-11-30T12:00:01.2000000Z Syncing repository...\n")
	b.WriteString("2026-11-30T12:00:02.0000000Z ##[endgroup]\n")
	b.WriteString("2026-11-30T12:00:02.1000000Z ##[group]Run go test -race ./...\n")
	b.WriteString("2026-11-30T12:00:02.2000000Z ##[command]go test -race ./...\n")
	for i := 0; i < 24; i++ {
		fmt.Fprintf(&b, "2026-11-30T12:00:%02d.0000000Z ok  \tgithub.com/%s/%s/internal/pkg%02d\t0.%03ds\n", 3+i, owner, repo, i, 110+i*9)
	}
	b.WriteString("2026-11-30T12:00:29.0000000Z --- FAIL: TestImportBatch (0.21s)\n")
	b.WriteString("2026-11-30T12:00:29.1000000Z     import_test.go:88: expected 500 subscribers, got 499\n")
	b.WriteString("2026-11-30T12:00:29.2000000Z FAIL\tgithub.com/acme/api/internal/importer\t1.204s\n")
	b.WriteString("2026-11-30T12:00:29.3000000Z ##[error]Process completed with exit code 1.\n")
	b.WriteString("2026-11-30T12:00:29.4000000Z ##[warning]Node.js 20 actions are deprecated. Update actions/setup-go to v5.\n")
	return b.String(), nil
}

func (d *DemoProvider) MergePRs(_ context.Context, prs []PR, _ string, auto bool) []MergeItemResult {
	d.mu.Lock()
	defer d.mu.Unlock()
	res := make([]MergeItemResult, len(prs))
	for i, pr := range prs {
		r := MergeItemResult{Repo: pr.Repo, Number: pr.Number, Title: pr.Title, URL: pr.URL}
		switch {
		case d.merged[pr.Key()] || !pr.IsOpen():
			r.Message = "Pull request is not open"
		case pr.Mergeable == "CONFLICTING":
			r.Message = "Pull request has merge conflicts"
		case !auto && !pr.Ready():
			r.Message = "Branch protection requires checks and reviews before merging"
		case auto && pr.Ready():
			r.Message = "Pull request is already clean; merge it directly"
		case auto:
			d.auto[pr.Key()] = true
			r.OK = true
			r.Message = "demo mode: auto-merge simulated"
		default:
			d.merged[pr.Key()] = true
			r.OK = true
			r.Message = "demo mode: merge simulated"
		}
		res[i] = r
	}
	return res
}

func (d *DemoProvider) RerunFailedJobs(_ context.Context, _, _ string, runID int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cancels[runID] = false
	d.reruns[runID]++
	return nil
}

func (d *DemoProvider) RerunAllJobs(_ context.Context, _, _ string, runID int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cancels[runID] = false
	d.reruns[runID]++
	return nil
}

func (d *DemoProvider) RerunJob(_ context.Context, _, _ string, jobID int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	runID := jobID / 10
	d.cancels[runID] = false
	d.reruns[runID]++
	return nil
}

func (d *DemoProvider) CancelRun(_ context.Context, _, _ string, runID int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cancels[runID] = true
	return nil
}
