package ghclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-github/v93/github"

	"github.com/nklmilojevic/runwall/internal/cli/config"
)

func TestBuildPRSearchQueries(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	hasRev := false
	f := config.FilterConfig{
		Name:             "Test",
		Kind:             config.FilterKindPRs,
		Scopes:           []string{"org"},
		Path:             "acme",
		Labels:           []string{"team:platform", "!wip"},
		BaseBranch:       "main",
		HasReviewer:      &hasRev,
		UpdatedAfterDays: 7,
	}
	qs := BuildPRSearchQueries(f, "is:open", now)
	if len(qs) != 1 {
		t.Fatalf("expected 1 query, got %d", len(qs))
	}
	q := qs[0]
	for _, want := range []string{"org:acme", "is:pr", "is:open", "label:team:platform", "-label:wip", "base:main", "review:none", "updated:>=2026-11-23"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q missing %q", q, want)
		}
	}
}

func TestParseGitRemoteRepo(t *testing.T) {
	tests := []struct {
		raw, host, want string
	}{
		{"git@github.com:nklmilojevic/runwall.git", "github.com", "nklmilojevic/runwall"},
		{"https://github.com/nklmilojevic/runwall.git", "github.com", "nklmilojevic/runwall"},
		{"ssh://git@github.com/acme/api", "github.com", "acme/api"},
		{"git@ghe.example.com:acme/api.git", "ghe.example.com", "acme/api"},
		{"git@gitlab.com:acme/api.git", "github.com", ""},
	}
	for _, tc := range tests {
		if got := ParseGitRemoteRepo(tc.raw, tc.host); got != tc.want {
			t.Errorf("ParseGitRemoteRepo(%q, %q) = %q, want %q", tc.raw, tc.host, got, tc.want)
		}
	}
}

func TestClientGraphQLSearchAndETagRuns(t *testing.T) {
	headSHA := strings.Repeat("a", 40)
	var runCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "4999")

		switch {
		case r.URL.Path == "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alice", "name": "Alice"})
		case strings.HasSuffix(r.URL.Path, "/graphql"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"search": map[string]any{
						"issueCount": 1,
						"pageInfo":   map[string]any{"hasNextPage": false, "endCursor": ""},
						"nodes": []any{
							map[string]any{
								"id": "PR_1", "number": 42, "title": "Fix race condition", "url": "https://github.com/acme/api/pull/42",
								"state": "OPEN", "isDraft": false,
								"createdAt": "2026-11-29T10:00:00Z", "updatedAt": "2026-11-30T10:00:00Z",
								"headRefName": "fix/race", "baseRefName": "main", "headRefOid": headSHA,
								"additions": 20, "deletions": 5, "changedFiles": 2,
								"mergeable": "MERGEABLE", "mergeStateStatus": "CLEAN", "reviewDecision": "APPROVED",
								"author": map[string]any{"__typename": "User", "login": "bob"},
								"repository": map[string]any{
									"nameWithOwner": "acme/api", "name": "api", "url": "https://github.com/acme/api",
									"owner": map[string]any{"login": "acme"}, "viewerPermission": "WRITE",
									"viewerDefaultMergeMethod": "SQUASH", "squashMergeAllowed": true, "autoMergeAllowed": true,
								},
								"comments": map[string]any{
									"totalCount": 1,
									"nodes": []any{
										map[string]any{
											"author": map[string]any{"login": "kritikal-github[bot]"},
											"body":   "<!-- kritika:pr-42 -->\nConfidence Score: 5/5\nLast reviewed commit: [a](https://github.com/acme/api/commit/" + headSHA + ")",
											"url":    "https://github.com/acme/api/pull/42#issuecomment-1",
										},
									},
								},
								"reviewThreads": map[string]any{
									"totalCount": 1,
									"nodes":      []any{map[string]any{"isResolved": false}},
								},
								"commits": map[string]any{
									"nodes": []any{map[string]any{"commit": map[string]any{"statusCheckRollup": map[string]any{"state": "SUCCESS"}}}},
								},
							},
						},
					},
				},
			})
		case r.URL.Path == "/repos/acme/api/actions/runs":
			n := runCalls.Add(1)
			if n > 1 && r.Header.Get("If-None-Match") == `"etag-v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"etag-v1"`)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count": 1,
				"workflow_runs": []any{
					map[string]any{
						"id": 1001, "name": "CI", "run_number": 55, "run_attempt": 1,
						"event": "push", "head_branch": "main", "head_sha": headSHA,
						"display_title": "Merge #42", "status": "completed", "conclusion": "success",
						"created_at": "2026-11-30T11:00:00Z", "updated_at": "2026-11-30T11:02:00Z",
						"actor":    map[string]any{"login": "alice", "type": "User"},
						"html_url": "https://github.com/acme/api/actions/runs/1001",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := New("github.com", "tok", 5*time.Second, 2)
	if err != nil {
		t.Fatal(err)
	}
	base := srv.URL + "/"
	c.gh, err = github.NewClient(
		github.WithHTTPClient(&http.Client{Timeout: 5 * time.Second, Transport: &condTransport{base: http.DefaultTransport}}),
		github.WithAuthToken("tok"),
		github.WithURLs(&base, nil),
	)
	if err != nil {
		t.Fatal(err)
	}
	c.graphqlURL = srv.URL + "/graphql"

	v, err := c.Viewer(context.Background())
	if err != nil || v.Login != "alice" {
		t.Fatalf("Viewer = %+v, err=%v", v, err)
	}

	res, err := c.FetchPRs(context.Background(), config.FilterConfig{
		Name: "Reviewing", Kind: config.FilterKindPRs, Scopes: []string{"review_requested"}, State: "open",
	}, 40, 40)
	if err != nil {
		t.Fatalf("FetchPRs: %v", err)
	}
	if len(res.PRs) != 1 {
		t.Fatalf("expected 1 PR, got %d", len(res.PRs))
	}
	pr := res.PRs[0]
	if !pr.Ready() || !pr.KritikaPass() || pr.UnresolvedThreads != 1 || !pr.CanWrite {
		t.Fatalf("unexpected PR parsed: %+v", pr)
	}

	// Fetch runs twice; second call should hit conditional ETag 304 and still return the cached run.
	rf := config.FilterConfig{Name: "Runs", Kind: config.FilterKindRuns, Repos: []string{"acme/api"}, Limit: 20}
	r1, err := c.FetchRuns(context.Background(), rf, nil)
	if err != nil || len(r1.Runs) != 1 {
		t.Fatalf("FetchRuns 1 = %+v, err=%v", r1, err)
	}
	r2, err := c.FetchRuns(context.Background(), rf, nil)
	if err != nil || len(r2.Runs) != 1 || r2.Runs[0].ID != 1001 {
		t.Fatalf("FetchRuns 2 (ETag) = %+v, err=%v", r2, err)
	}
}

func TestClientWritablePRsBatch(t *testing.T) {
	headSHA := strings.Repeat("b", 40)
	var gqlQueries int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/user/repos":
			_ = json.NewEncoder(w).Encode([]any{
				// Writable with open issues -> queried
				map[string]any{"full_name": "acme/api", "default_branch": "main", "open_issues_count": 3, "archived": false, "permissions": map[string]any{"push": true}},
				// Writable with 0 open issues -> skipped for open PRs!
				map[string]any{"full_name": "acme/empty", "default_branch": "main", "open_issues_count": 0, "archived": false, "permissions": map[string]any{"push": true}},
				// Read-only -> skipped
				map[string]any{"full_name": "other/readonly", "default_branch": "main", "open_issues_count": 5, "archived": false, "permissions": map[string]any{"push": false}},
				// Archived -> skipped
				map[string]any{"full_name": "acme/old", "default_branch": "main", "open_issues_count": 2, "archived": true, "permissions": map[string]any{"admin": true}},
			})
		case strings.HasSuffix(r.URL.Path, "/graphql"):
			gqlQueries++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"r0": map[string]any{
						"nameWithOwner": "acme/api", "name": "api", "url": "https://github.com/acme/api",
						"owner": map[string]any{"login": "acme"}, "viewerPermission": "WRITE",
						"viewerDefaultMergeMethod": "SQUASH", "squashMergeAllowed": true, "autoMergeAllowed": true,
						"pullRequests": map[string]any{
							"nodes": []any{
								map[string]any{
									"id": "PR_ren", "number": 99, "title": "chore(deps): update deps", "url": "https://github.com/acme/api/pull/99",
									"state": "OPEN", "isDraft": false,
									"createdAt": "2026-11-30T09:00:00Z", "updatedAt": "2026-11-30T10:00:00Z",
									"headRefName": "renovate/deps", "baseRefName": "main", "headRefOid": headSHA,
									"mergeable": "MERGEABLE", "mergeStateStatus": "CLEAN",
									"author": map[string]any{"__typename": "Bot", "login": "renovate"},
									"commits": map[string]any{
										"nodes": []any{map[string]any{"commit": map[string]any{"statusCheckRollup": map[string]any{"state": "SUCCESS"}}}},
									},
								},
							},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := New("github.com", "tok", 5*time.Second, 2)
	if err != nil {
		t.Fatal(err)
	}
	base := srv.URL + "/"
	c.gh, err = github.NewClient(
		github.WithHTTPClient(&http.Client{Timeout: 5 * time.Second}),
		github.WithAuthToken("tok"),
		github.WithURLs(&base, nil),
	)
	if err != nil {
		t.Fatal(err)
	}
	c.graphqlURL = srv.URL + "/graphql"

	res, err := c.FetchPRs(context.Background(), config.FilterConfig{
		Name: "All PRs", Kind: config.FilterKindPRs, Scopes: []string{"writable"}, State: "open",
	}, 100, 40)
	if err != nil {
		t.Fatalf("FetchPRs(writable): %v", err)
	}
	if gqlQueries != 1 {
		t.Fatalf("expected 1 batched GraphQL query, got %d", gqlQueries)
	}
	if len(res.PRs) != 1 || res.PRs[0].Number != 99 || !res.PRs[0].AuthorBot || !res.PRs[0].Ready() {
		t.Fatalf("unexpected writable PRs: %+v", res.PRs)
	}

	// Filtering to a different account excludes acme repos before querying GraphQL.
	c.SetAccounts([]string{"personal-user"})
	gqlQueries = 0
	res2, err := c.FetchPRs(context.Background(), config.FilterConfig{
		Name: "All PRs", Kind: config.FilterKindPRs, Scopes: []string{"writable"}, State: "open",
	}, 100, 40)
	if err != nil {
		t.Fatalf("FetchPRs(accounts): %v", err)
	}
	if gqlQueries != 0 || len(res2.PRs) != 0 {
		t.Fatalf("expected 0 GraphQL queries and 0 PRs for non-matching account, got queries=%d prs=%d", gqlQueries, len(res2.PRs))
	}
}

func TestDemoProviderLifecycle(t *testing.T) {
	p := NewDemoProvider(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	ctx := context.Background()

	res, err := p.FetchPRs(ctx, config.FilterConfig{
		Name: "Reviewing", Kind: config.FilterKindPRs, Scopes: []string{"review_requested"}, State: "open",
	}, 40, 40)
	if err != nil || len(res.PRs) == 0 {
		t.Fatalf("expected demo PRs, got %d err=%v", len(res.PRs), err)
	}
	var readyPR PR
	for _, pr := range res.PRs {
		if pr.Ready() {
			readyPR = pr
			break
		}
	}
	if readyPR.Number == 0 {
		t.Fatal("expected at least one ready demo PR")
	}
	det, err := p.FetchPRDetail(ctx, readyPR.Owner, readyPR.RepoName, readyPR.Number)
	if err != nil || len(det.Checks) == 0 {
		t.Fatalf("FetchPRDetail: %+v err=%v", det, err)
	}
	mres := p.MergePRs(ctx, []PR{readyPR}, "squash", false)
	if len(mres) != 1 || !mres[0].OK {
		t.Fatalf("expected demo merge to succeed, got %+v", mres)
	}

	runs, err := p.FetchRuns(ctx, config.FilterConfig{Name: "Runs", Kind: config.FilterKindRuns, Limit: 20}, nil)
	if err != nil || len(runs.Runs) == 0 {
		t.Fatalf("expected demo runs, got %d err=%v", len(runs.Runs), err)
	}
	rdet, err := p.FetchRunDetail(ctx, runs.Runs[0].Owner, runs.Runs[0].RepoName, runs.Runs[0].ID)
	if err != nil || len(rdet.Jobs) == 0 {
		t.Fatalf("FetchRunDetail: err=%v jobs=%d", err, len(rdet.Jobs))
	}
	rawLog, err := p.FetchJobLog(ctx, runs.Runs[0].Owner, runs.Runs[0].RepoName, rdet.Jobs[0].ID)
	if err != nil || !strings.Contains(rawLog, "##[error]") {
		t.Fatalf("expected demo job log with error marker, err=%v", err)
	}
}
