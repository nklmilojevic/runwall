package ghclient

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/go-github/v93/github"

	"github.com/nklmilojevic/runwall/internal/cli/config"
	"github.com/nklmilojevic/runwall/internal/pulls"
)

const (
	maxLogBytes    = 32 << 20
	stuckThreshold = 5 * time.Minute
	repoCacheTTL   = 10 * time.Minute
)

// Client implements Provider against GitHub (github.com or GitHub Enterprise Server).
type Client struct {
	gh          *github.Client
	logHTTP     *http.Client
	graphqlURL  string
	host        string
	concurrency int
	now         func() time.Time

	mu          sync.Mutex
	accounts    []string
	viewerLogin string
	rate        RateInfo
	etags       map[string]cachedRuns
	repoCache   map[string]cachedRepoList
}

// SetAccounts restricts repository discovery and results to the given owner logins (empty = all).
func (c *Client) SetAccounts(accounts []string) {
	c.mu.Lock()
	c.accounts = slices.Clone(accounts)
	c.mu.Unlock()
}

func (c *Client) allowedOwner(owner string, filterOwners []string) bool {
	if len(filterOwners) > 0 && !containsFold(filterOwners, owner) {
		return false
	}
	c.mu.Lock()
	accs := c.accounts
	c.mu.Unlock()
	if len(accs) > 0 && !containsFold(accs, owner) {
		return false
	}
	return true
}

type cachedRuns struct {
	etag string
	runs []Run
}

type cachedRepoList struct {
	at    time.Time
	repos []repoInfo
}

type repoInfo struct {
	FullName        string
	DefaultBranch   string
	OpenIssuesCount int
}

// New creates a GitHub API client authenticated with token.
func New(host, token string, timeout time.Duration, concurrency int) (*Client, error) {
	if host == "" {
		host = "github.com"
	}
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	if concurrency <= 0 {
		concurrency = 4
	}
	apiURL := RESTURL(host)
	base := apiURL + "/"
	httpClient := &http.Client{
		Timeout:   timeout,
		Transport: &condTransport{base: http.DefaultTransport},
	}
	gh, err := github.NewClient(
		github.WithHTTPClient(httpClient),
		github.WithAuthToken(token),
		github.WithURLs(&base, nil),
	)
	if err != nil {
		return nil, err
	}
	return &Client{
		gh:          gh,
		logHTTP:     &http.Client{Timeout: max(timeout, 30*time.Second)},
		graphqlURL:  pulls.GraphQLURL(apiURL),
		host:        host,
		concurrency: concurrency,
		now:         time.Now,
		etags:       make(map[string]cachedRuns),
		repoCache:   make(map[string]cachedRepoList),
	}, nil
}

// RESTURL returns the GitHub REST API base URL for host.
func RESTURL(host string) string {
	host = strings.TrimPrefix(strings.TrimPrefix(strings.TrimRight(host, "/"), "https://"), "http://")
	if host == "" || strings.EqualFold(host, "github.com") {
		return "https://api.github.com"
	}
	return "https://" + host + "/api/v3"
}

func (c *Client) recordRate(resp *github.Response) {
	if resp == nil || resp.Rate.Limit == 0 {
		return
	}
	c.mu.Lock()
	c.rate = RateInfo{
		Remaining: resp.Rate.Remaining,
		Limit:     resp.Rate.Limit,
		Reset:     resp.Rate.Reset.Time,
	}
	c.mu.Unlock()
}

func (c *Client) currentRate() RateInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rate
}

// Viewer verifies credentials and returns the authenticated user's login and rate limit.
func (c *Client) Viewer(ctx context.Context) (ViewerInfo, error) {
	u, resp, err := c.gh.Users.Get(ctx, "")
	c.recordRate(resp)
	if err != nil {
		return ViewerInfo{}, err
	}
	c.mu.Lock()
	c.viewerLogin = u.GetLogin()
	rate := c.rate
	c.mu.Unlock()
	return ViewerInfo{
		Login:     u.GetLogin(),
		Name:      u.GetName(),
		RateLimit: rate,
	}, nil
}

func (c *Client) ensureViewer(ctx context.Context) (string, error) {
	c.mu.Lock()
	login := c.viewerLogin
	c.mu.Unlock()
	if login != "" {
		return login, nil
	}
	v, err := c.Viewer(ctx)
	if err != nil {
		return "", err
	}
	return v.Login, nil
}

type gqlError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type gqlResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []gqlError      `json:"errors"`
}

func (c *Client) graphql(ctx context.Context, query string, vars map[string]any, out any) ([]gqlError, error) {
	req, err := c.gh.NewRequest(ctx, http.MethodPost, c.graphqlURL, map[string]any{
		"query":     query,
		"variables": vars,
	})
	if err != nil {
		return nil, err
	}
	var resp gqlResponse
	ghResp, err := c.gh.Do(req, &resp)
	c.recordRate(ghResp)
	if err != nil {
		return nil, err
	}
	if len(resp.Data) > 0 && string(resp.Data) != "null" && out != nil {
		if err := json.Unmarshal(resp.Data, out); err != nil {
			return resp.Errors, fmt.Errorf("decode GraphQL response: %w", err)
		}
	}
	return resp.Errors, nil
}

func gqlErrorsText(errs []gqlError) string {
	msgs := make([]string, 0, len(errs))
	for _, e := range errs {
		msgs = append(msgs, e.Message)
	}
	return strings.Join(msgs, "; ")
}

const repoMetaFields = `
	nameWithOwner name url
	owner { login }
	viewerPermission
	viewerDefaultMergeMethod mergeCommitAllowed squashMergeAllowed rebaseMergeAllowed autoMergeAllowed`

const prNodeFields = `
	id number title url state isDraft createdAt updatedAt mergedAt closedAt
	headRefName baseRefName headRefOid
	additions deletions changedFiles
	mergeable mergeStateStatus reviewDecision
	autoMergeRequest { enabledAt }
	author { __typename login }
	mergedBy { login }
	assignees(first: 10) { nodes { login } }
	reviewRequests(first: 10) {
		nodes {
			requestedReviewer {
				__typename
				... on User { login }
				... on Team { slug }
			}
		}
	}
	latestReviews(first: 10) {
		nodes { state author { login } }
	}
	labels(first: 15) { nodes { name } }
	comments(first: 10) {
		totalCount
		nodes { author { login } body url }
	}
	reviewThreads(first: 20) {
		totalCount
		nodes { isResolved }
	}
	commits(last: 1) {
		nodes { commit { statusCheckRollup { state } } }
	}`

const prSearchQuery = `query($q: String!, $first: Int!, $after: String) {
	search(query: $q, type: ISSUE, first: $first, after: $after) {
		issueCount
		pageInfo { hasNextPage endCursor }
		nodes {
			... on PullRequest {` + prNodeFields + `
				repository {` + repoMetaFields + `
				}
			}
		}
	}
}`

type gqlRepoMeta struct {
	NameWithOwner string `json:"nameWithOwner"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
	ViewerPermission         string `json:"viewerPermission"`
	ViewerDefaultMergeMethod string `json:"viewerDefaultMergeMethod"`
	MergeCommitAllowed       bool   `json:"mergeCommitAllowed"`
	SquashMergeAllowed       bool   `json:"squashMergeAllowed"`
	RebaseMergeAllowed       bool   `json:"rebaseMergeAllowed"`
	AutoMergeAllowed         bool   `json:"autoMergeAllowed"`
}

type gqlRepoPRs struct {
	gqlRepoMeta
	PullRequests struct {
		Nodes []*gqlSearchPR `json:"nodes"`
	} `json:"pullRequests"`
}

type gqlSearchPR struct {
	ID               string    `json:"id"`
	Number           int       `json:"number"`
	Title            string    `json:"title"`
	URL              string    `json:"url"`
	State            string    `json:"state"`
	IsDraft          bool      `json:"isDraft"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
	MergedAt         time.Time `json:"mergedAt"`
	ClosedAt         time.Time `json:"closedAt"`
	HeadRefName      string    `json:"headRefName"`
	BaseRefName      string    `json:"baseRefName"`
	HeadRefOid       string    `json:"headRefOid"`
	Additions        int       `json:"additions"`
	Deletions        int       `json:"deletions"`
	ChangedFiles     int       `json:"changedFiles"`
	Mergeable        string    `json:"mergeable"`
	MergeStateStatus string    `json:"mergeStateStatus"`
	ReviewDecision   string    `json:"reviewDecision"`
	AutoMergeRequest *struct {
		EnabledAt time.Time `json:"enabledAt"`
	} `json:"autoMergeRequest"`
	Author *struct {
		Typename string `json:"__typename"`
		Login    string `json:"login"`
	} `json:"author"`
	MergedBy *struct {
		Login string `json:"login"`
	} `json:"mergedBy"`
	Repository gqlRepoMeta `json:"repository"`
	Assignees  struct {
		Nodes []*struct {
			Login string `json:"login"`
		} `json:"nodes"`
	} `json:"assignees"`
	ReviewRequests struct {
		Nodes []*struct {
			RequestedReviewer *struct {
				Typename string `json:"__typename"`
				Login    string `json:"login"`
				Slug     string `json:"slug"`
			} `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	LatestReviews struct {
		Nodes []*struct {
			State  string `json:"state"`
			Author *struct {
				Login string `json:"login"`
			} `json:"author"`
		} `json:"nodes"`
	} `json:"latestReviews"`
	Labels struct {
		Nodes []*struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	Comments struct {
		TotalCount int `json:"totalCount"`
		Nodes      []*struct {
			Author *struct {
				Login string `json:"login"`
			} `json:"author"`
			Body string `json:"body"`
			URL  string `json:"url"`
		} `json:"nodes"`
	} `json:"comments"`
	ReviewThreads struct {
		TotalCount int `json:"totalCount"`
		Nodes      []*struct {
			IsResolved bool `json:"isResolved"`
		} `json:"nodes"`
	} `json:"reviewThreads"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					State string `json:"state"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

func convertSearchPR(p gqlSearchPR) PR {
	pr := PR{
		Owner:            p.Repository.Owner.Login,
		RepoName:         p.Repository.Name,
		Repo:             p.Repository.NameWithOwner,
		RepoURL:          p.Repository.URL,
		NodeID:           p.ID,
		Number:           p.Number,
		Title:            p.Title,
		URL:              p.URL,
		State:            p.State,
		Draft:            p.IsDraft,
		HeadRef:          p.HeadRefName,
		BaseRef:          p.BaseRefName,
		HeadSHA:          p.HeadRefOid,
		CreatedAt:        p.CreatedAt,
		UpdatedAt:        p.UpdatedAt,
		MergedAt:         p.MergedAt,
		ClosedAt:         p.ClosedAt,
		Additions:        p.Additions,
		Deletions:        p.Deletions,
		ChangedFiles:     p.ChangedFiles,
		Mergeable:        p.Mergeable,
		MergeState:       p.MergeStateStatus,
		ReviewDecision:   p.ReviewDecision,
		AutoMerge:        p.AutoMergeRequest != nil,
		AutoMergeAllowed: p.Repository.AutoMergeAllowed,
		DefaultMethod:    strings.ToLower(p.Repository.ViewerDefaultMergeMethod),
		CommentCount:     p.Comments.TotalCount,
	}
	switch p.Repository.ViewerPermission {
	case "ADMIN", "MAINTAIN", "WRITE":
		pr.CanWrite = true
	}
	if p.Repository.SquashMergeAllowed {
		pr.Methods = append(pr.Methods, pulls.MethodSquash)
	}
	if p.Repository.MergeCommitAllowed {
		pr.Methods = append(pr.Methods, pulls.MethodMerge)
	}
	if p.Repository.RebaseMergeAllowed {
		pr.Methods = append(pr.Methods, pulls.MethodRebase)
	}
	if !pulls.ValidMethod(pr.DefaultMethod) {
		pr.DefaultMethod = pulls.MethodMerge
		if len(pr.Methods) > 0 {
			pr.DefaultMethod = pr.Methods[0]
		}
	}
	if p.Author != nil {
		pr.Author, pr.AuthorBot = p.Author.Login, p.Author.Typename == "Bot"
	}
	if p.MergedBy != nil {
		pr.MergedBy = p.MergedBy.Login
	}
	for _, a := range p.Assignees.Nodes {
		if a != nil && a.Login != "" {
			pr.Assignees = append(pr.Assignees, a.Login)
		}
	}
	for _, rr := range p.ReviewRequests.Nodes {
		if rr == nil || rr.RequestedReviewer == nil {
			continue
		}
		name := rr.RequestedReviewer.Login
		if name == "" && rr.RequestedReviewer.Slug != "" {
			name = "@" + rr.RequestedReviewer.Slug
		}
		if name != "" && !slices.Contains(pr.Reviewers, name) {
			pr.Reviewers = append(pr.Reviewers, name)
		}
	}
	for _, rev := range p.LatestReviews.Nodes {
		if rev == nil || rev.Author == nil || rev.Author.Login == "" {
			continue
		}
		if rev.State == "APPROVED" && !slices.Contains(pr.Approvers, rev.Author.Login) {
			pr.Approvers = append(pr.Approvers, rev.Author.Login)
		}
		if !slices.Contains(pr.Reviewers, rev.Author.Login) && rev.State != "COMMENTED" {
			pr.Reviewers = append(pr.Reviewers, rev.Author.Login)
		}
	}
	for _, l := range p.Labels.Nodes {
		if l != nil && l.Name != "" {
			pr.Labels = append(pr.Labels, l.Name)
		}
	}
	for _, c := range p.Comments.Nodes {
		if c != nil && c.Author != nil {
			if k := pulls.ParseKritika(c.Author.Login, c.Body, c.URL); k != nil {
				pr.Kritika = k
			}
		}
	}
	for _, t := range p.ReviewThreads.Nodes {
		if t != nil && !t.IsResolved {
			pr.UnresolvedThreads++
		}
	}
	if n := p.Commits.Nodes; len(n) > 0 && n[0].Commit.StatusCheckRollup != nil {
		pr.ChecksState = n[0].Commit.StatusCheckRollup.State
	}
	return pr
}

// BuildPRSearchQueries builds the GitHub search query string(s) for a filter and state partition.
func BuildPRSearchQueries(f config.FilterConfig, stateQualifier string, now time.Time) []string {
	common := make([]string, 0, 8)
	common = append(common, "is:pr")
	if stateQualifier != "" {
		common = append(common, stateQualifier)
	}
	if f.Author != "" {
		common = append(common, "author:"+quoteQualifier(f.Author))
	}
	if f.Assignee != "" {
		common = append(common, "assignee:"+quoteQualifier(f.Assignee))
	}
	if f.Reviewer != "" {
		common = append(common, "review-requested:"+quoteQualifier(f.Reviewer))
	}
	if f.HasReviewer != nil && !*f.HasReviewer {
		common = append(common, "review:none")
	}
	if f.BaseBranch != "" {
		common = append(common, "base:"+quoteQualifier(f.BaseBranch))
	}
	if f.Milestone != "" {
		common = append(common, "milestone:"+quoteQualifier(f.Milestone))
	}
	for _, lbl := range f.Labels {
		if neg, isNeg := strings.CutPrefix(lbl, "!"); isNeg {
			common = append(common, "-label:"+quoteQualifier(neg))
		} else {
			common = append(common, "label:"+quoteQualifier(lbl))
		}
	}
	if f.UpdatedAfterDays > 0 {
		since := now.AddDate(0, 0, -f.UpdatedAfterDays).UTC().Format("2006-01-02")
		common = append(common, "updated:>="+since)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		common = append(common, q)
	}
	common = append(common, "sort:updated-desc")

	queries := make([]string, 0, len(f.Scopes))
	for _, sc := range f.Scopes {
		if sc == "writable" {
			continue
		}
		parts := make([]string, 0, len(common)+2)
		switch sc {
		case "review_requested":
			parts = append(parts, "review-requested:@me")
		case "assigned":
			parts = append(parts, "assignee:@me")
		case "authored":
			parts = append(parts, "author:@me")
		case "involved":
			parts = append(parts, "involves:@me")
		case "mentions":
			parts = append(parts, "mentions:@me")
		case "org":
			parts = append(parts, "org:"+quoteQualifier(f.Path))
		case "user":
			parts = append(parts, "user:"+quoteQualifier(f.Path))
		case "repo":
			parts = append(parts, "repo:"+quoteQualifier(f.Path))
		case "search":
			// Narrowed purely by labels/author/query/etc.
		}
		parts = append(parts, common...)
		queries = append(queries, strings.Join(parts, " "))
	}
	return queries
}

func quoteQualifier(v string) string {
	if strings.ContainsAny(v, " \t\"") {
		return strconv.Quote(v)
	}
	return v
}

func (c *Client) runSearchQuery(ctx context.Context, query string, capN int) ([]PR, bool, error) {
	if capN <= 0 {
		capN = 40
	}
	var out []PR
	var cursor *string
	hitCap := false
	for len(out) < capN {
		pageSize := min(50, capN-len(out))
		vars := map[string]any{
			"q":     query,
			"first": pageSize,
		}
		if cursor != nil {
			vars["after"] = *cursor
		}
		var data struct {
			Search struct {
				IssueCount int `json:"issueCount"`
				PageInfo   struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []*gqlSearchPR `json:"nodes"`
			} `json:"search"`
		}
		gerrs, err := c.graphql(ctx, prSearchQuery, vars, &data)
		if err != nil {
			return out, hitCap, err
		}
		if len(gerrs) > 0 && len(data.Search.Nodes) == 0 {
			return out, hitCap, errors.New(gqlErrorsText(gerrs))
		}
		for _, n := range data.Search.Nodes {
			if n != nil && n.Number > 0 {
				out = append(out, convertSearchPR(*n))
			}
		}
		if !data.Search.PageInfo.HasNextPage || data.Search.PageInfo.EndCursor == "" {
			break
		}
		if len(out) >= capN {
			hitCap = true
			break
		}
		next := data.Search.PageInfo.EndCursor
		cursor = &next
	}
	return out, hitCap, nil
}

const (
	writableReposPerQuery = 8
	writablePRsPerRepo    = 25
)

func (c *Client) writableRepos(ctx context.Context) ([]repoInfo, error) {
	return c.cachedRepos(ctx, "user:writable", func() ([]repoInfo, error) {
		var out []repoInfo
		opts := &github.RepositoryListByAuthenticatedUserOptions{
			Affiliation: "owner,collaborator,organization_member",
			Sort:        "pushed",
			Direction:   "desc",
			ListOptions: github.ListOptions{PerPage: 100},
		}
		for page := 0; page < 5; page++ {
			repos, resp, err := c.gh.Repositories.ListByAuthenticatedUser(ctx, opts)
			c.recordRate(resp)
			if err != nil {
				if len(out) > 0 {
					return out, nil
				}
				return nil, err
			}
			for _, r := range repos {
				if r == nil || r.GetArchived() {
					continue
				}
				p := r.GetPermissions()
				if !p.GetPush() && !p.GetMaintain() && !p.GetAdmin() {
					continue
				}
				out = append(out, repoInfo{
					FullName:        r.GetFullName(),
					DefaultBranch:   r.GetDefaultBranch(),
					OpenIssuesCount: r.GetOpenIssuesCount(),
				})
			}
			if resp == nil || resp.NextPage == 0 {
				break
			}
			opts.Page = resp.NextPage
		}
		return out, nil
	})
}

func (c *Client) fetchWritablePRs(ctx context.Context, f config.FilterConfig) ([]PR, []error) {
	repos, err := c.writableRepos(ctx)
	if err != nil {
		return nil, []error{err}
	}
	candidates := make([]repoInfo, 0, len(repos))
	openOnly := f.State == "open" || f.State == ""
	for _, r := range repos {
		owner, _, ok := SplitRepo(r.FullName)
		if !ok || !c.allowedOwner(owner, f.Owners) {
			continue
		}
		if openOnly && r.OpenIssuesCount == 0 {
			continue
		}
		candidates = append(candidates, r)
	}
	if !openOnly && len(candidates) > 40 {
		candidates = candidates[:40]
	} else if len(candidates) > 200 {
		candidates = candidates[:200]
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	gqlStates := "[OPEN]"
	switch f.State {
	case "merged":
		gqlStates = "[MERGED]"
	case "closed":
		gqlStates = "[CLOSED]"
	case "all":
		gqlStates = "[OPEN, MERGED, CLOSED]"
	}

	var chunks [][]repoInfo
	for i := 0; i < len(candidates); i += writableReposPerQuery {
		chunks = append(chunks, candidates[i:min(i+writableReposPerQuery, len(candidates))])
	}

	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		sem  = make(chan struct{}, c.concurrency)
		out  []PR
		errs []error
	)
	for _, chunk := range chunks {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			prs, cerr := c.fetchWritableChunkWithSplit(ctx, chunk, gqlStates)
			mu.Lock()
			defer mu.Unlock()
			out = append(out, prs...)
			if cerr != nil {
				errs = append(errs, cerr)
			}
		})
	}
	wg.Wait()
	return out, errs
}

func isTransientGraphQL5xx(err error) bool {
	if err == nil {
		return false
	}
	var ge *github.ErrorResponse
	if errors.As(err, &ge) && ge.Response != nil && ge.Response.StatusCode >= 500 {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, ": 502") || strings.Contains(msg, ": 503") || strings.Contains(msg, ": 504")
}

// fetchWritableChunkWithSplit retries transient GitHub GraphQL 5xx errors by splitting the
// repo batch in half, preventing a single heavy repository from breaking an entire chunk.
func (c *Client) fetchWritableChunkWithSplit(ctx context.Context, repos []repoInfo, gqlStates string) ([]PR, error) {
	prs, err := c.fetchWritableChunk(ctx, repos, gqlStates)
	if err == nil || !isTransientGraphQL5xx(err) || len(repos) <= 1 {
		return prs, err
	}
	mid := len(repos) / 2
	left, lerr := c.fetchWritableChunkWithSplit(ctx, repos[:mid], gqlStates)
	right, rerr := c.fetchWritableChunkWithSplit(ctx, repos[mid:], gqlStates)
	return append(left, right...), errors.Join(lerr, rerr)
}

func (c *Client) fetchWritableChunk(ctx context.Context, repos []repoInfo, gqlStates string) ([]PR, error) {
	var q strings.Builder
	q.WriteString("query(")
	vars := make(map[string]any, len(repos)*2)
	valid := make([]repoInfo, 0, len(repos))
	for _, r := range repos {
		owner, name, ok := SplitRepo(r.FullName)
		if !ok {
			continue
		}
		idx := len(valid)
		if idx > 0 {
			q.WriteString(", ")
		}
		fmt.Fprintf(&q, "$o%d: String!, $n%d: String!", idx, idx)
		vars[fmt.Sprintf("o%d", idx)] = owner
		vars[fmt.Sprintf("n%d", idx)] = name
		valid = append(valid, r)
	}
	if len(valid) == 0 {
		return nil, nil
	}
	q.WriteString(") {")
	for i := range valid {
		fmt.Fprintf(&q, "\n r%d: repository(owner: $o%d, name: $n%d) {%s\n  pullRequests(states: %s, first: %d, orderBy: {field: UPDATED_AT, direction: DESC}) { nodes {%s} }\n }",
			i, i, i, repoMetaFields, gqlStates, writablePRsPerRepo, prNodeFields)
	}
	q.WriteString("\n}")

	data := map[string]*gqlRepoPRs{}
	gerrs, err := c.graphql(ctx, q.String(), vars, &data)
	if err != nil {
		return nil, err
	}
	var out []PR
	for i := range valid {
		r := data["r"+strconv.Itoa(i)]
		if r == nil {
			continue
		}
		for _, node := range r.PullRequests.Nodes {
			if node == nil || node.Number <= 0 {
				continue
			}
			node.Repository = r.gqlRepoMeta
			out = append(out, convertSearchPR(*node))
		}
	}
	if len(gerrs) > 0 {
		return out, errors.New(gqlErrorsText(gerrs))
	}
	return out, nil
}

// FetchPRs queries GitHub (batched writable repos and/or GraphQL search) for one PR filter tab.
func (c *Client) FetchPRs(ctx context.Context, f config.FilterConfig, openCap, closedCap int) (FetchResult, error) {
	viewerLogin := ""
	if len(f.ExcludeScopes) > 0 {
		var err error
		if viewerLogin, err = c.ensureViewer(ctx); err != nil {
			return FetchResult{}, err
		}
	}

	type querySpec struct {
		q      string
		capN   int
		isOpen bool
	}
	now := c.now()
	var specs []querySpec
	switch f.State {
	case "open", "":
		for _, q := range BuildPRSearchQueries(f, "is:open", now) {
			specs = append(specs, querySpec{q: q, capN: openCap, isOpen: true})
		}
	case "merged":
		for _, q := range BuildPRSearchQueries(f, "is:merged", now) {
			specs = append(specs, querySpec{q: q, capN: closedCap, isOpen: false})
		}
	case "closed":
		for _, q := range BuildPRSearchQueries(f, "is:closed -is:merged", now) {
			specs = append(specs, querySpec{q: q, capN: closedCap, isOpen: false})
		}
	case "all":
		for _, q := range BuildPRSearchQueries(f, "is:open", now) {
			specs = append(specs, querySpec{q: q, capN: openCap, isOpen: true})
		}
		for _, q := range BuildPRSearchQueries(f, "is:closed", now) {
			specs = append(specs, querySpec{q: q, capN: closedCap, isOpen: false})
		}
	}

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		sem     = make(chan struct{}, c.concurrency)
		openMap = map[string]PR{}
		doneMap = map[string]PR{}
		errs    []error
		hitCap  bool
	)

	addPR := func(pr PR) {
		target := doneMap
		if pr.IsOpen() {
			target = openMap
		}
		if prev, ok := target[pr.Key()]; !ok || pr.UpdatedAt.After(prev.UpdatedAt) {
			target[pr.Key()] = pr
		}
	}

	if slices.Contains(f.Scopes, "writable") {
		wg.Go(func() {
			prs, werrs := c.fetchWritablePRs(ctx, f)
			mu.Lock()
			defer mu.Unlock()
			errs = append(errs, werrs...)
			for _, pr := range prs {
				addPR(pr)
			}
		})
	}

	for _, sp := range specs {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			prs, capped, err := c.runSearchQuery(ctx, sp.q, sp.capN)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
			}
			if capped {
				hitCap = true
			}
			for _, pr := range prs {
				addPR(pr)
			}
		})
	}
	wg.Wait()

	// Filter client-side criteria and cap open and closed separately.
	filterAndCap := func(m map[string]PR, capN int) ([]PR, bool) {
		items := make([]PR, 0, len(m))
		for _, pr := range m {
			if !c.allowedOwner(pr.Owner, f.Owners) || !matchesClientPRFilters(pr, f, viewerLogin, now) {
				continue
			}
			items = append(items, pr)
		}
		slices.SortFunc(items, func(a, b PR) int {
			return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.Key(), b.Key()))
		})
		capped := false
		if capN > 0 && len(items) > capN {
			items = items[:capN]
			capped = true
		}
		return items, capped
	}

	openPRs, openCapped := filterAndCap(openMap, openCap)
	closedPRs, closedCapped := filterAndCap(doneMap, closedCap)
	combined := make([]PR, 0, len(openPRs)+len(closedPRs))
	combined = append(combined, openPRs...)
	combined = append(combined, closedPRs...)

	res := FetchResult{
		PRs:       combined,
		HitCap:    hitCap || openCapped || closedCapped,
		RateLimit: c.currentRate(),
	}
	if len(errs) > 0 {
		if len(combined) == 0 {
			return res, errors.Join(errs...)
		}
		res.Partial = true
		res.Warning = errors.Join(errs...).Error()
	}
	return res, nil
}

func matchesClientPRFilters(pr PR, f config.FilterConfig, viewerLogin string, now time.Time) bool {
	if f.ReadyOnly && !pr.Ready() {
		return false
	}
	if f.KritikaPass && !pr.KritikaPass() {
		return false
	}
	if f.Author != "" && !strings.EqualFold(pr.Author, f.Author) {
		return false
	}
	if f.Assignee != "" && !containsFold(pr.Assignees, f.Assignee) {
		return false
	}
	if f.Reviewer != "" && !containsFold(pr.Reviewers, f.Reviewer) {
		return false
	}
	if f.BaseBranch != "" && pr.BaseRef != f.BaseBranch {
		return false
	}
	if f.UpdatedAfterDays > 0 && !pr.UpdatedAt.IsZero() && pr.UpdatedAt.Before(now.AddDate(0, 0, -f.UpdatedAfterDays)) {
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
	if f.HasReviewer != nil {
		has := len(pr.Reviewers) > 0
		if *f.HasReviewer != has {
			return false
		}
	}
	for _, ex := range f.ExcludeScopes {
		switch ex {
		case "authored":
			if strings.EqualFold(pr.Author, viewerLogin) {
				return false
			}
		case "assigned":
			if containsFold(pr.Assignees, viewerLogin) {
				return false
			}
		case "review_requested":
			if containsFold(pr.Reviewers, viewerLogin) {
				return false
			}
		}
	}
	return true
}

func containsFold(list []string, target string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, target) })
}

const prDetailQuery = `query($o: String!, $n: String!, $num: Int!) {
	repository(owner: $o, name: $n) {
		nameWithOwner name url
		owner { login }
		viewerPermission
		viewerDefaultMergeMethod mergeCommitAllowed squashMergeAllowed rebaseMergeAllowed autoMergeAllowed
		pullRequest(number: $num) {
			id number title body url state isDraft createdAt updatedAt mergedAt closedAt
			headRefName baseRefName headRefOid
			additions deletions changedFiles
			mergeable mergeStateStatus reviewDecision
			autoMergeRequest { enabledAt }
			author { __typename login }
			mergedBy { login }
			assignees(first: 10) { nodes { login } }
			reviewRequests(first: 10) {
				nodes {
					requestedReviewer {
						__typename
						... on User { login }
						... on Team { slug }
					}
				}
			}
			latestReviews(first: 10) { nodes { state author { login } } }
			labels(first: 15) { nodes { name } }
			comments(last: 50) {
				totalCount
				nodes {
					author { __typename login }
					body
					createdAt
					url
				}
			}
			reviewThreads(first: 50) {
				totalCount
				nodes {
					isResolved isOutdated path line
					comments(first: 20) {
						nodes {
							author { __typename login }
							body
							bodyText
							createdAt
							url
						}
					}
				}
			}
			commits(last: 1) {
				nodes {
					commit {
						statusCheckRollup {
							state
							contexts(first: 100) {
								nodes {
									__typename
									... on CheckRun { name status conclusion detailsUrl url checkSuite { workflowRun { databaseId } } }
									... on StatusContext { context state targetUrl description }
								}
							}
						}
					}
				}
			}
		}
	}
}`

// FetchPRDetail fetches full details, checks, discussions, and kritika findings for one PR.
func (c *Client) FetchPRDetail(ctx context.Context, owner, repo string, number int) (PRDetail, error) {
	var data struct {
		Repository *struct {
			NameWithOwner string `json:"nameWithOwner"`
			Name          string `json:"name"`
			URL           string `json:"url"`
			Owner         struct {
				Login string `json:"login"`
			} `json:"owner"`
			ViewerPermission         string `json:"viewerPermission"`
			ViewerDefaultMergeMethod string `json:"viewerDefaultMergeMethod"`
			MergeCommitAllowed       bool   `json:"mergeCommitAllowed"`
			SquashMergeAllowed       bool   `json:"squashMergeAllowed"`
			RebaseMergeAllowed       bool   `json:"rebaseMergeAllowed"`
			AutoMergeAllowed         bool   `json:"autoMergeAllowed"`
			PullRequest              *struct {
				gqlSearchPR
				Body     string `json:"body"`
				Comments struct {
					TotalCount int `json:"totalCount"`
					Nodes      []*struct {
						Author *struct {
							Typename string `json:"__typename"`
							Login    string `json:"login"`
						} `json:"author"`
						Body      string    `json:"body"`
						CreatedAt time.Time `json:"createdAt"`
						URL       string    `json:"url"`
					} `json:"nodes"`
				} `json:"comments"`
				ReviewThreads struct {
					TotalCount int `json:"totalCount"`
					Nodes      []*struct {
						IsResolved bool   `json:"isResolved"`
						IsOutdated bool   `json:"isOutdated"`
						Path       string `json:"path"`
						Line       int    `json:"line"`
						Comments   struct {
							Nodes []*struct {
								Author *struct {
									Typename string `json:"__typename"`
									Login    string `json:"login"`
								} `json:"author"`
								Body      string    `json:"body"`
								BodyText  string    `json:"bodyText"`
								CreatedAt time.Time `json:"createdAt"`
								URL       string    `json:"url"`
							} `json:"nodes"`
						} `json:"comments"`
					} `json:"nodes"`
				} `json:"reviewThreads"`
				Commits struct {
					Nodes []struct {
						Commit struct {
							StatusCheckRollup *struct {
								State    string `json:"state"`
								Contexts struct {
									Nodes []*struct {
										Typename   string `json:"__typename"`
										Name       string `json:"name"`
										Status     string `json:"status"`
										Conclusion string `json:"conclusion"`
										DetailsURL string `json:"detailsUrl"`
										URL        string `json:"url"`
										CheckSuite *struct {
											WorkflowRun *struct {
												DatabaseID int64 `json:"databaseId"`
											} `json:"workflowRun"`
										} `json:"checkSuite"`
										Context     string `json:"context"`
										State       string `json:"state"`
										TargetURL   string `json:"targetUrl"`
										Description string `json:"description"`
									} `json:"nodes"`
								} `json:"contexts"`
							} `json:"statusCheckRollup"`
						} `json:"commit"`
					} `json:"nodes"`
				} `json:"commits"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}

	gerrs, err := c.graphql(ctx, prDetailQuery, map[string]any{"o": owner, "n": repo, "num": number}, &data)
	if err != nil {
		return PRDetail{}, err
	}
	if data.Repository == nil || data.Repository.PullRequest == nil {
		if len(gerrs) > 0 {
			return PRDetail{}, errors.New(gqlErrorsText(gerrs))
		}
		return PRDetail{}, pulls.ErrNotFound
	}
	r := data.Repository
	p := r.PullRequest
	base := p.gqlSearchPR
	base.Repository.NameWithOwner = r.NameWithOwner
	base.Repository.Name = r.Name
	base.Repository.URL = r.URL
	base.Repository.Owner.Login = r.Owner.Login
	base.Repository.ViewerPermission = r.ViewerPermission
	base.Repository.ViewerDefaultMergeMethod = r.ViewerDefaultMergeMethod
	base.Repository.MergeCommitAllowed = r.MergeCommitAllowed
	base.Repository.SquashMergeAllowed = r.SquashMergeAllowed
	base.Repository.RebaseMergeAllowed = r.RebaseMergeAllowed
	base.Repository.AutoMergeAllowed = r.AutoMergeAllowed

	pr := convertSearchPR(base)
	pr.CommentCount = p.Comments.TotalCount

	d := PRDetail{PR: pr, Body: p.Body}
	for _, cm := range p.Comments.Nodes {
		if cm == nil {
			continue
		}
		author, bot := "ghost", false
		if cm.Author != nil {
			author, bot = cm.Author.Login, cm.Author.Typename == "Bot"
		}
		if k := pulls.ParseKritika(author, cm.Body, cm.URL); k != nil {
			d.Kritika = k
		}
		d.Comments = append(d.Comments, Comment{
			Author:    author,
			AuthorBot: bot,
			Body:      cm.Body,
			CreatedAt: cm.CreatedAt,
			URL:       cm.URL,
		})
	}
	unresolved := 0
	for _, th := range p.ReviewThreads.Nodes {
		if th == nil {
			continue
		}
		if !th.IsResolved {
			unresolved++
		}
		rt := ReviewThread{
			Path:       th.Path,
			Line:       th.Line,
			IsResolved: th.IsResolved,
			IsOutdated: th.IsOutdated,
		}
		for i, cm := range th.Comments.Nodes {
			if cm == nil {
				continue
			}
			author, bot := "ghost", false
			if cm.Author != nil {
				author, bot = cm.Author.Login, cm.Author.Typename == "Bot"
			}
			rt.Comments = append(rt.Comments, Comment{
				Author:    author,
				AuthorBot: bot,
				Body:      cm.Body,
				CreatedAt: cm.CreatedAt,
				URL:       cm.URL,
			})
			if i == 0 && !th.IsResolved && pulls.IsKritikaBot(author) {
				text := strings.Join(strings.Fields(cmp.Or(cm.BodyText, cm.Body)), " ")
				if runes := []rune(text); len(runes) > 400 {
					text = string(runes[:400]) + "…"
				}
				d.Findings = append(d.Findings, pulls.Finding{
					Path:     th.Path,
					Line:     th.Line,
					URL:      cm.URL,
					Text:     text,
					Outdated: th.IsOutdated,
				})
			}
		}
		if len(rt.Comments) > 0 {
			d.Threads = append(d.Threads, rt)
		}
	}
	d.UnresolvedThreads = unresolved

	if n := p.Commits.Nodes; len(n) > 0 && n[0].Commit.StatusCheckRollup != nil {
		d.ChecksState = n[0].Commit.StatusCheckRollup.State
		for _, ctxNode := range n[0].Commit.StatusCheckRollup.Contexts.Nodes {
			if ctxNode == nil {
				continue
			}
			if ctxNode.Typename == "StatusContext" {
				ch := pulls.Check{
					Name:        ctxNode.Context,
					Description: ctxNode.Description,
					URL:         ctxNode.TargetURL,
					Status:      "completed",
				}
				switch ctxNode.State {
				case "SUCCESS":
					ch.Conclusion = "success"
				case "FAILURE", "ERROR":
					ch.Conclusion = "failure"
				case "PENDING":
					ch.Status = "in_progress"
				default:
					ch.Status = "queued"
				}
				d.Checks = append(d.Checks, ch)
				continue
			}
			ch := pulls.Check{
				Name:       ctxNode.Name,
				Status:     strings.ToLower(ctxNode.Status),
				Conclusion: strings.ToLower(ctxNode.Conclusion),
				URL:        cmp.Or(ctxNode.DetailsURL, ctxNode.URL),
			}
			if ctxNode.CheckSuite != nil && ctxNode.CheckSuite.WorkflowRun != nil {
				ch.RunID = ctxNode.CheckSuite.WorkflowRun.DatabaseID
			}
			d.Checks = append(d.Checks, ch)
		}
	}
	return d, nil
}

// MergePRs merges (or enables auto-merge on) one or more PRs. PRs in the same repository
// run sequentially oldest-first because each merge advances the base branch.
func (c *Client) MergePRs(ctx context.Context, prs []PR, method string, auto bool) []MergeItemResult {
	results := make([]MergeItemResult, len(prs))
	type job struct {
		idx    int
		pr     PR
		method string
	}
	byRepo := map[string][]job{}
	for i, pr := range prs {
		results[i] = MergeItemResult{
			Repo:   pr.Repo,
			Number: pr.Number,
			Title:  pr.Title,
			URL:    pr.URL,
		}
		if !pr.CanWrite {
			results[i].Message = "you need write access to " + pr.Repo
			continue
		}
		m := method
		if !pulls.ValidMethod(m) {
			m = cmp.Or(pr.DefaultMethod, pulls.MethodMerge)
		}
		byRepo[pr.Repo] = append(byRepo[pr.Repo], job{idx: i, pr: pr, method: m})
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, c.concurrency)
	for _, jobs := range byRepo {
		slices.SortFunc(jobs, func(a, b job) int { return cmp.Compare(a.pr.Number, b.pr.Number) })
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			for _, j := range jobs {
				var err error
				if auto {
					err = c.enableAutoMerge(ctx, j.pr, j.method)
				} else {
					err = c.mergePR(ctx, j.pr, j.method)
				}
				if err == nil {
					results[j.idx].OK = true
				} else {
					results[j.idx].Message = err.Error()
				}
			}
		})
	}
	wg.Wait()
	return results
}

func (c *Client) mergePR(ctx context.Context, pr PR, method string) error {
	_, resp, err := c.gh.PullRequests.Merge(ctx, pr.Owner, pr.RepoName, pr.Number, "", &github.PullRequestOptions{
		SHA:         pr.HeadSHA,
		MergeMethod: method,
	})
	c.recordRate(resp)
	return err
}

func (c *Client) enableAutoMerge(ctx context.Context, pr PR, method string) error {
	if pr.NodeID == "" {
		return errors.New("missing PR node id for auto-merge")
	}
	const mutation = `mutation($id: ID!, $method: PullRequestMergeMethod!, $sha: GitObjectID) {
		enablePullRequestAutoMerge(input: {pullRequestId: $id, mergeMethod: $method, expectedHeadOid: $sha}) {
			clientMutationId
		}
	}`
	gerrs, err := c.graphql(ctx, mutation, map[string]any{
		"id":     pr.NodeID,
		"method": strings.ToUpper(method),
		"sha":    pr.HeadSHA,
	}, nil)
	if err != nil {
		return err
	}
	if len(gerrs) > 0 {
		return pulls.Refused{Message: gqlErrorsText(gerrs)}
	}
	return nil
}

// FetchRuns lists recent GitHub Actions workflow runs for a Runs tab.
func (c *Client) FetchRuns(ctx context.Context, f config.FilterConfig, extraRepos []string) (FetchResult, error) {
	repos, err := c.resolveRunRepos(ctx, f, extraRepos)
	if err != nil {
		return FetchResult{RateLimit: c.currentRate()}, err
	}
	if len(repos) == 0 {
		return FetchResult{RateLimit: c.currentRate()}, nil
	}

	now := c.now()
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		sem  = make(chan struct{}, c.concurrency)
		all  []Run
		errs []error
	)

	perRepo := max(15, min(50, f.Limit))
	for _, ri := range repos {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			runs, rerr := c.fetchRepoRuns(ctx, ri, perRepo, now)
			mu.Lock()
			defer mu.Unlock()
			if rerr != nil {
				errs = append(errs, fmt.Errorf("%s: %w", ri.FullName, rerr))
				return
			}
			all = append(all, runs...)
		})
	}
	wg.Wait()

	includeBots := true
	if f.IncludeBots != nil {
		includeBots = *f.IncludeBots
	}
	defaultBranches := make(map[string]string, len(repos))
	for _, r := range repos {
		defaultBranches[r.FullName] = r.DefaultBranch
	}

	filtered := make([]Run, 0, len(all))
	for _, r := range all {
		if !matchesRunFilter(r, f, includeBots, defaultBranches[r.Repo]) {
			continue
		}
		filtered = append(filtered, r)
	}
	slices.SortFunc(filtered, func(a, b Run) int {
		at := cmp.Or(a.RunStartedAt, a.CreatedAt)
		bt := cmp.Or(b.RunStartedAt, b.CreatedAt)
		return cmp.Or(bt.Compare(at), cmp.Compare(b.ID, a.ID))
	})
	hitCap := false
	if f.Limit > 0 && len(filtered) > f.Limit {
		filtered = filtered[:f.Limit]
		hitCap = true
	}

	res := FetchResult{
		Runs:      filtered,
		HitCap:    hitCap,
		RateLimit: c.currentRate(),
	}
	if len(errs) > 0 {
		if len(filtered) == 0 {
			return res, errors.Join(errs...)
		}
		res.Partial = true
		res.Warning = errors.Join(errs...).Error()
	}
	return res, nil
}

func (c *Client) resolveRunRepos(ctx context.Context, f config.FilterConfig, extraRepos []string) ([]repoInfo, error) {
	if len(f.Repos) > 0 {
		out := make([]repoInfo, 0, len(f.Repos))
		for _, full := range f.Repos {
			out = append(out, repoInfo{FullName: full})
		}
		return out, nil
	}
	if f.Org != "" {
		return c.cachedRepos(ctx, "org:"+strings.ToLower(f.Org), func() ([]repoInfo, error) {
			repos, resp, err := c.gh.Repositories.ListByOrg(ctx, f.Org, &github.RepositoryListByOrgOptions{
				Sort:        "pushed",
				Direction:   "desc",
				ListOptions: github.ListOptions{PerPage: 15},
			})
			c.recordRate(resp)
			if err != nil {
				// Fall back to user repos if org is actually a user login.
				urepos, uresp, uerr := c.gh.Repositories.ListByUser(ctx, f.Org, &github.RepositoryListByUserOptions{
					Sort:        "pushed",
					Direction:   "desc",
					ListOptions: github.ListOptions{PerPage: 15},
				})
				c.recordRate(uresp)
				if uerr != nil {
					return nil, err
				}
				repos = urepos
			}
			return toRepoInfos(repos, 12), nil
		})
	}

	// Auto-discovery: current git origin repo + recently pushed repos + repos from PR tabs.
	seen := map[string]bool{}
	var out []repoInfo
	add := func(r repoInfo) {
		key := strings.ToLower(r.FullName)
		if key == "" || seen[key] {
			return
		}
		if owner, _, ok := SplitRepo(r.FullName); ok && !c.allowedOwner(owner, f.Owners) {
			return
		}
		seen[key] = true
		out = append(out, r)
	}

	if cur := detectCurrentGitRepo(c.host); cur != "" {
		add(repoInfo{FullName: cur})
	}
	for _, r := range extraRepos {
		if len(out) >= 12 {
			break
		}
		add(repoInfo{FullName: r})
	}
	recent, err := c.writableRepos(ctx)
	if err == nil {
		for _, r := range recent {
			if len(out) >= 12 {
				break
			}
			add(r)
		}
	} else if len(out) == 0 {
		return nil, err
	}
	return out, nil
}

func (c *Client) cachedRepos(ctx context.Context, key string, fetch func() ([]repoInfo, error)) ([]repoInfo, error) {
	c.mu.Lock()
	entry, ok := c.repoCache[key]
	c.mu.Unlock()
	if ok && c.now().Sub(entry.at) < repoCacheTTL {
		return entry.repos, nil
	}
	repos, err := fetch()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.repoCache[key] = cachedRepoList{at: c.now(), repos: repos}
	c.mu.Unlock()
	return repos, nil
}

func toRepoInfos(repos []*github.Repository, capN int) []repoInfo {
	var out []repoInfo
	for _, r := range repos {
		if r == nil || r.GetArchived() {
			continue
		}
		out = append(out, repoInfo{
			FullName:      r.GetFullName(),
			DefaultBranch: r.GetDefaultBranch(),
		})
		if len(out) >= capN {
			break
		}
	}
	return out
}

func (c *Client) fetchRepoRuns(ctx context.Context, ri repoInfo, perPage int, now time.Time) ([]Run, error) {
	owner, name, ok := SplitRepo(ri.FullName)
	if !ok {
		return nil, fmt.Errorf("invalid repo %q", ri.FullName)
	}
	c.mu.Lock()
	cached, hasCached := c.etags[ri.FullName]
	c.mu.Unlock()

	reqCtx := ctx
	if hasCached && cached.etag != "" {
		reqCtx = context.WithValue(ctx, etagCtxKey{}, cached.etag)
	}
	opts := &github.ListWorkflowRunsOptions{ListOptions: github.ListOptions{PerPage: perPage}}
	wrs, resp, err := c.gh.Actions.ListRepositoryWorkflowRuns(reqCtx, owner, name, opts)
	c.recordRate(resp)
	if resp != nil && resp.StatusCode == http.StatusNotModified && hasCached {
		return cached.runs, nil
	}
	if err != nil {
		return nil, err
	}
	runs := make([]Run, 0, len(wrs.WorkflowRuns))
	for _, wr := range wrs.WorkflowRuns {
		if wr == nil {
			continue
		}
		runs = append(runs, convertRun(wr, owner, name, c.host, now))
	}
	if resp != nil {
		if etag := resp.Header.Get("ETag"); etag != "" {
			c.mu.Lock()
			c.etags[ri.FullName] = cachedRuns{etag: etag, runs: runs}
			c.mu.Unlock()
		}
	}
	return runs, nil
}

type etagCtxKey struct{}

type condTransport struct {
	base http.RoundTripper
}

func (t *condTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if etag, ok := req.Context().Value(etagCtxKey{}).(string); ok && etag != "" && req.Method == http.MethodGet {
		clone := req.Clone(req.Context())
		clone.Header.Set("If-None-Match", etag)
		return t.base.RoundTrip(clone)
	}
	return t.base.RoundTrip(req)
}

func convertRun(wr *github.WorkflowRun, owner, name, host string, now time.Time) Run {
	created := wr.GetCreatedAt().Time
	started := wr.GetRunStartedAt().Time
	updated := wr.GetUpdatedAt().Time
	refStart := started
	if refStart.IsZero() {
		refStart = created
	}
	dur := 0
	if !refStart.IsZero() {
		end := updated
		if wr.GetStatus() != "completed" {
			end = now
		}
		if end.After(refStart) {
			dur = int(end.Sub(refStart).Seconds())
		}
	}
	status := wr.GetStatus()
	stuck := (status == "queued" || status == "requested" || status == "pending") && !refStart.IsZero() && now.Sub(refStart) > stuckThreshold
	actor := wr.GetActor().GetLogin()
	actorBot := strings.EqualFold(wr.GetActor().GetType(), "Bot") || strings.HasSuffix(actor, "[bot]")
	title := wr.GetDisplayTitle()
	if title == "" && wr.HeadCommit != nil {
		title = strings.SplitN(wr.HeadCommit.GetMessage(), "\n", 2)[0]
	}
	return Run{
		ID:           wr.GetID(),
		Owner:        owner,
		RepoName:     name,
		Repo:         owner + "/" + name,
		WorkflowID:   wr.GetWorkflowID(),
		WorkflowName: cmp.Or(wr.GetName(), "workflow"),
		RunNumber:    wr.GetRunNumber(),
		RunAttempt:   max(1, wr.GetRunAttempt()),
		Event:        wr.GetEvent(),
		HeadBranch:   wr.GetHeadBranch(),
		HeadSHA:      wr.GetHeadSHA(),
		Title:        title,
		Actor:        actor,
		ActorBot:     actorBot,
		Status:       status,
		Conclusion:   wr.GetConclusion(),
		Stuck:        stuck,
		CreatedAt:    created,
		RunStartedAt: started,
		UpdatedAt:    updated,
		DurationSecs: dur,
		HTMLURL:      wr.GetHTMLURL(),
		RepoURL:      fmt.Sprintf("https://%s/%s/%s", host, owner, name),
	}
}

func matchesRunFilter(r Run, f config.FilterConfig, includeBots bool, defaultBranch string) bool {
	if !includeBots && r.ActorBot {
		return false
	}
	if f.Branch != "" && r.HeadBranch != f.Branch {
		return false
	}
	if f.DefaultBranchOnly && defaultBranch != "" && r.HeadBranch != defaultBranch {
		return false
	}
	if f.Event != "" && !strings.EqualFold(r.Event, f.Event) {
		return false
	}
	if f.Actor != "" && !strings.EqualFold(r.Actor, f.Actor) {
		return false
	}
	if f.Workflow != "" && !strings.Contains(strings.ToLower(r.WorkflowName), strings.ToLower(f.Workflow)) {
		return false
	}
	switch f.RunStatus {
	case "active":
		if !r.IsActive() {
			return false
		}
	case "queued":
		if r.Status != "queued" && r.Status != "requested" && r.Status != "pending" {
			return false
		}
	case "in_progress":
		if r.Status != "in_progress" {
			return false
		}
	case "stuck":
		if !r.Stuck {
			return false
		}
	case "failure":
		if !r.IsFailed() {
			return false
		}
	case "success":
		if r.Status != "completed" || r.Conclusion != "success" {
			return false
		}
	case "cancelled":
		if r.Status != "completed" || r.Conclusion != "cancelled" {
			return false
		}
	}
	return true
}

// FetchRunDetail fetches one workflow run along with its jobs, steps, and check annotations.
func (c *Client) FetchRunDetail(ctx context.Context, owner, repo string, runID int64) (RunDetail, error) {
	wr, resp, err := c.gh.Actions.GetWorkflowRunByID(ctx, owner, repo, runID)
	c.recordRate(resp)
	if err != nil {
		return RunDetail{}, err
	}
	run := convertRun(wr, owner, repo, c.host, c.now())
	jobsResp, jresp, err := c.gh.Actions.ListWorkflowJobs(ctx, owner, repo, runID, &github.ListWorkflowJobsOptions{
		Filter:      "latest",
		ListOptions: github.ListOptions{PerPage: 100},
	})
	c.recordRate(jresp)
	if err != nil {
		return RunDetail{Run: run}, err
	}
	jobs := make([]Job, 0, len(jobsResp.Jobs))
	for _, j := range jobsResp.Jobs {
		if j == nil {
			continue
		}
		job := Job{
			ID:          j.GetID(),
			RunID:       runID,
			Name:        j.GetName(),
			Status:      j.GetStatus(),
			Conclusion:  j.GetConclusion(),
			RunnerName:  j.GetRunnerName(),
			Labels:      j.Labels,
			CreatedAt:   j.GetCreatedAt().Time,
			StartedAt:   j.GetStartedAt().Time,
			CompletedAt: j.GetCompletedAt().Time,
			HTMLURL:     j.GetHTMLURL(),
			CheckRunID:  j.GetID(),
		}
		for _, st := range j.Steps {
			if st == nil {
				continue
			}
			job.Steps = append(job.Steps, Step{
				Number:      int(st.GetNumber()),
				Name:        st.GetName(),
				Status:      st.GetStatus(),
				Conclusion:  st.GetConclusion(),
				StartedAt:   st.GetStartedAt().Time,
				CompletedAt: st.GetCompletedAt().Time,
			})
		}
		if job.Conclusion == "failure" || job.Conclusion == "timed_out" {
			if anns, aresp, aerr := c.gh.Checks.ListCheckRunAnnotations(ctx, owner, repo, job.CheckRunID, &github.ListOptions{PerPage: 30}); aerr == nil {
				c.recordRate(aresp)
				for _, a := range anns {
					if a == nil {
						continue
					}
					job.Annotations = append(job.Annotations, Annotation{
						Level:   a.GetAnnotationLevel(),
						Path:    a.GetPath(),
						Line:    a.GetStartLine(),
						Title:   a.GetTitle(),
						Message: a.GetMessage(),
					})
				}
			}
		}
		jobs = append(jobs, job)
	}
	return RunDetail{Run: run, Jobs: jobs}, nil
}

// FetchJobLog downloads a finished GitHub Actions job's raw log.
func (c *Client) FetchJobLog(ctx context.Context, owner, repo string, jobID int64) (string, error) {
	u, resp, err := c.gh.Actions.GetWorkflowJobLogs(ctx, owner, repo, jobID, 1)
	c.recordRate(resp)
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone) {
			return "", errors.New("job log unavailable (GitHub only publishes logs after a job completes)")
		}
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	dl, err := c.logHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer dl.Body.Close()
	if dl.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download job log: %s", dl.Status)
	}
	b, err := io.ReadAll(io.LimitReader(dl.Body, maxLogBytes))
	return string(b), err
}

func (c *Client) RerunFailedJobs(ctx context.Context, owner, repo string, runID int64) error {
	resp, err := c.gh.Actions.RerunFailedJobsByID(ctx, owner, repo, runID)
	c.recordRate(resp)
	return err
}

func (c *Client) RerunAllJobs(ctx context.Context, owner, repo string, runID int64) error {
	resp, err := c.gh.Actions.RerunWorkflowByID(ctx, owner, repo, runID)
	c.recordRate(resp)
	return err
}

func (c *Client) RerunJob(ctx context.Context, owner, repo string, jobID int64) error {
	resp, err := c.gh.Actions.RerunJobByID(ctx, owner, repo, jobID)
	c.recordRate(resp)
	return err
}

func (c *Client) CancelRun(ctx context.Context, owner, repo string, runID int64) error {
	resp, err := c.gh.Actions.CancelWorkflowRunByID(ctx, owner, repo, runID)
	c.recordRate(resp)
	return err
}

// detectCurrentGitRepo extracts "owner/repo" from the current working directory's origin remote
// if it matches host.
func detectCurrentGitRepo(host string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return ParseGitRemoteRepo(strings.TrimSpace(string(out)), host)
}

// ParseGitRemoteRepo parses an HTTPS or SSH Git remote URL matching host into "owner/repo".
func ParseGitRemoteRepo(raw, host string) string {
	if host == "" {
		host = "github.com"
	}
	raw = strings.TrimSpace(raw)
	raw = strings.TrimSuffix(raw, ".git")
	// SSH: git@github.com:owner/repo
	if after, ok := strings.CutPrefix(raw, "git@"+host+":"); ok {
		if strings.Count(after, "/") == 1 {
			return after
		}
		return ""
	}
	// ssh://git@github.com/owner/repo or https://github.com/owner/repo
	for _, prefix := range []string{"https://" + host + "/", "http://" + host + "/", "ssh://git@" + host + "/"} {
		if after, ok := strings.CutPrefix(raw, prefix); ok {
			parts := strings.Split(strings.Trim(after, "/"), "/")
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				return parts[0] + "/" + parts[1]
			}
		}
	}
	return ""
}
