package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/go-github/v93/github"

	"github.com/nklmilojevic/runwall/internal/auth"
	"github.com/nklmilojevic/runwall/internal/pulls"
	"github.com/nklmilojevic/runwall/internal/store"
)

// PullSource reads and merges pull requests. gh is the viewer's own client, nil in demo mode.
type PullSource interface {
	List(ctx context.Context, gh *github.Client, repos []store.Repo) ([]pulls.PR, error)
	Merge(ctx context.Context, gh *github.Client, repo store.Repo, t pulls.Target, method string) error
	EnableAutoMerge(ctx context.Context, gh *github.Client, repo store.Repo, t pulls.Target, method string) error
	Detail(ctx context.Context, gh *github.Client, repo store.Repo, number int) (pulls.Detail, error)
}

// pullCacheTTL keeps filter changes from re-reading GitHub. Refresh and merges bypass it.
const pullCacheTTL = time.Minute

// pullFetchTimeout bounds a PR list fetch once detached from an individual browser request.
const pullFetchTimeout = 45 * time.Second

// maxBulk caps one merge request, so a single click can't run for many minutes.
const maxBulk = 100

type pullCache struct {
	mu       sync.Mutex
	gen      map[int64]uint64
	entries  map[int64]pullEntry
	inflight map[int64]*pullFlight
}

type pullFlight struct {
	done  chan struct{}
	entry pullEntry
}

type pullEntry struct {
	at  time.Time
	prs []pulls.PR
	err error
}

func (c *pullCache) get(user int64, now time.Time) (pullEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[user]
	return e, ok && now.Sub(e.at) < pullCacheTTL
}

func (c *pullCache) getOrInflight(user int64, now time.Time, refresh bool) (pullEntry, bool, *pullFlight) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !refresh {
		if e, ok := c.entries[user]; ok && now.Sub(e.at) < pullCacheTTL {
			return e, true, nil
		}
	}
	return pullEntry{}, false, c.inflight[user]
}

func (c *pullCache) startOrJoin(user int64, run func() pullEntry) *pullFlight {
	c.mu.Lock()
	if f, ok := c.inflight[user]; ok {
		c.mu.Unlock()
		return f
	}
	if c.inflight == nil {
		c.inflight = map[int64]*pullFlight{}
	}
	startGen := c.gen[user]
	f := &pullFlight{done: make(chan struct{})}
	c.inflight[user] = f
	c.mu.Unlock()

	go func() {
		e := run()
		c.mu.Lock()
		if c.inflight[user] == f {
			delete(c.inflight, user)
		}
		// Never cache failed or partial results, so a transient error or disconnect can't stick.
		if e.err == nil && c.gen[user] == startGen {
			if c.entries == nil {
				c.entries = map[int64]pullEntry{}
			}
			c.entries[user] = e
		}
		c.mu.Unlock()
		f.entry = e
		close(f.done)
	}()
	return f
}

func (c *pullCache) put(user int64, e pullEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[int64]pullEntry{}
	}
	c.entries[user] = e
}

func (c *pullCache) drop(user int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen == nil {
		c.gen = map[int64]uint64{}
	}
	c.gen[user]++
	delete(c.entries, user)
	delete(c.inflight, user)
}

var errSignIn = errors.New("GitHub sign-in expired")

// viewerGitHub returns the viewer's own GitHub client, or nil in demo mode.
func (s *Server) viewerGitHub(ctx context.Context, v *auth.Viewer) (*github.Client, error) {
	switch {
	case s.Demo:
		return nil, nil
	case s.ghFor != nil:
		return s.ghFor(ctx, v)
	}
	return v.GitHub(ctx)
}

// openPulls returns the open pull requests in the repos the viewer can push to.
// Fetches are deduplicated per user and detached from an individual HTTP request's
// cancellation so a browser reload joins the in-flight work instead of aborting it.
func (s *Server) openPulls(ctx context.Context, v *auth.Viewer, refresh bool) (pullEntry, error) {
	now := s.Now()
	if e, ok, f := s.prCache.getOrInflight(v.User.ID, now, refresh); ok {
		return e, nil
	} else if f != nil {
		select {
		case <-f.done:
			return f.entry, nil
		case <-ctx.Done():
			return pullEntry{}, ctx.Err()
		}
	}
	repos, err := s.Store.VisibleRepos(ctx, v.Scope)
	if err != nil {
		return pullEntry{}, err
	}
	writable := map[int64]bool{}
	if !v.Demo {
		if writable, err = s.Store.WritableRepos(ctx, v.User.ID); err != nil {
			return pullEntry{}, err
		}
	}
	repos = slices.DeleteFunc(repos, func(r store.Repo) bool { return r.Archived || (!v.Demo && !writable[r.ID]) })
	if len(repos) == 0 {
		e := pullEntry{at: now}
		s.prCache.put(v.User.ID, e)
		return e, nil
	}

	gh, err := s.viewerGitHub(ctx, v)
	if err != nil {
		if ctx.Err() != nil {
			return pullEntry{}, ctx.Err()
		}
		return pullEntry{}, errSignIn
	}
	workBase := context.WithoutCancel(ctx)
	f := s.prCache.startOrJoin(v.User.ID, func() pullEntry {
		work, cancel := context.WithTimeout(workBase, pullFetchTimeout)
		defer cancel()
		prs, lerr := s.Pulls.List(work, gh, repos)
		if lerr != nil {
			s.Log.Warn("list pull requests", "login", v.User.Login, "err", lerr)
		}
		slices.SortFunc(prs, func(a, b pulls.PR) int {
			return cmp.Or(cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Number, b.Number))
		})
		return pullEntry{at: s.Now(), prs: prs, err: lerr}
	})
	select {
	case <-f.done:
		return f.entry, nil
	case <-ctx.Done():
		return pullEntry{}, ctx.Err()
	}
}

type pullFilter struct {
	Owner, Repo, Author        string
	ReadyOnly, Drafts, Kritika bool
}

func parsePullFilter(q url.Values) pullFilter {
	return pullFilter{Owner: q.Get("org"), Repo: q.Get("repo"), Author: q.Get("author"),
		ReadyOnly: q.Get("ready") == "1", Drafts: q.Get("drafts") == "1", Kritika: q.Get("kritika") == "1"}
}

func (f pullFilter) keep(p pulls.PR) bool {
	return (f.Owner == "" || p.Owner == f.Owner) && (f.Repo == "" || p.Repo == f.Repo) && (f.Author == "" || p.Author == f.Author) &&
		(!f.ReadyOnly || p.Ready()) && (f.Drafts || !p.Draft) && (!f.Kritika || p.KritikaPass())
}

func (f pullFilter) active() bool { return f != pullFilter{} }

type pullsView struct {
	shell
	Filter  pullFilter
	Owners  []string
	Repos   []string
	Authors []string
	Bots    map[string]bool
	PRs     []pulls.PR
	Runs    map[store.Head][]store.Run // the latest run of each workflow on each head commit
	Total   int
	At      time.Time
	Note    string
	// HasKritika shows the kritika filter only where kritika reviews pull requests.
	HasKritika bool
}

func pullNote(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, pulls.ErrPermission):
		return "GitHub refused some requests because the GitHub App lacks a permission. Give the App \"Pull requests: read\" and \"Contents: read and write\", then accept the new permissions on each installation."
	}
	return "Couldn't read the pull requests of some repositories. The list can be incomplete. Check the server log for details."
}

func (s *Server) pullRequests(w http.ResponseWriter, r *http.Request, v *auth.Viewer) {
	if v.Kiosk != nil {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	e, err := s.openPulls(ctx, v, r.URL.Query().Get("refresh") == "1")
	if errors.Is(err, errSignIn) {
		login := "/login?next=" + url.QueryEscape("/pulls")
		if isHTMX(r) {
			w.Header().Set("HX-Redirect", login)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, login, http.StatusFound)
		return
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return
		}
		s.fail(w, err)
		return
	}
	pv := pullsView{shell: s.shell(r, v, "pulls", "Pull requests"), Filter: parsePullFilter(r.URL.Query()),
		Total: len(e.prs), At: e.at, Note: pullNote(e.err), Bots: map[string]bool{}}
	for _, p := range e.prs {
		pv.Owners = append(pv.Owners, p.Owner)
		pv.Repos = append(pv.Repos, p.Repo)
		pv.Authors = append(pv.Authors, p.Author)
		pv.Bots[p.Author] = p.AuthorBot
		pv.HasKritika = pv.HasKritika || p.Kritika != nil
		if pv.Filter.keep(p) {
			pv.PRs = append(pv.PRs, p)
		}
	}
	for _, l := range []*[]string{&pv.Owners, &pv.Repos, &pv.Authors} {
		slices.Sort(*l)
		*l = slices.Compact(*l)
	}
	heads := make([]store.Head, 0, len(pv.PRs))
	for _, p := range pv.PRs {
		heads = append(heads, store.Head{RepoID: p.RepoID, SHA: p.HeadSHA})
	}
	if pv.Runs, err = s.Store.HeadRuns(ctx, heads); err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return
		}
		s.fail(w, err)
		return
	}
	if isHTMX(r) && r.Header.Get("HX-Target") == "pulls" {
		s.render(w, r, pullRows(pv))
		return
	}
	s.render(w, r, pullsPage(pv))
}

type mergeResult struct {
	Label string // owner/repo#number
	Title string
	URL   string
	OK    bool
	Msg   string
}

type mergeJob struct {
	idx    int
	repo   store.Repo
	target pulls.Target
	method string
}

func pullErrMessage(err error) string {
	var refused pulls.Refused
	var ge *github.ErrorResponse
	switch {
	case errors.Is(err, pulls.ErrPermission):
		return "The GitHub App lacks a permission for this. Check the App permissions in the README."
	case errors.As(err, &refused):
		return "GitHub refused: " + refused.Message + "."
	case errors.As(err, &ge) && ge.Response.StatusCode == http.StatusMethodNotAllowed:
		return "GitHub refused: " + ge.Message + "."
	}
	return githubMessage(err)
}

// mergePulls merges (or enables auto-merge on) the selected pull requests. Pull requests in
// the same repository merge one after another, because each merge moves the base branch.
func (s *Server) mergePulls(w http.ResponseWriter, r *http.Request, v *auth.Viewer) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Couldn't read the form.", http.StatusBadRequest)
		return
	}
	auto := r.PostForm.Get("action") == "auto"
	method := r.PostForm.Get("method")
	keys := slices.Compact(slices.Sorted(slices.Values(r.PostForm["pr"])))
	switch {
	case len(keys) == 0:
		toast(w, "error", "Select at least one pull request.")
		w.WriteHeader(http.StatusBadRequest)
		return
	case len(keys) > maxBulk:
		toast(w, "error", "Select at most "+strconv.Itoa(maxBulk)+" pull requests at a time.")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx := r.Context()

	known := map[string]pulls.PR{}
	if e, ok := s.prCache.get(v.User.ID, s.Now()); ok {
		for _, p := range e.prs {
			known[strconv.FormatInt(p.RepoID, 10)+"#"+strconv.Itoa(p.Number)] = p
		}
	}
	results := make([]mergeResult, len(keys))
	byRepo := map[int64][]mergeJob{}
	for i, k := range keys {
		t, err := pulls.ParseTarget(k)
		if err != nil {
			results[i] = mergeResult{Label: k, Msg: "This isn't a pull request reference."}
			continue
		}
		res := &results[i]
		res.Label = "#" + strconv.Itoa(t.Number)
		repo, err := s.Store.GetRepo(ctx, t.RepoID)
		visible, _ := s.Store.CanSeeRepo(ctx, v.Scope, t.RepoID)
		if err != nil || !visible {
			res.Msg = "Repository not found."
			continue
		}
		res.Label = repo.FullName + res.Label
		if p, ok := known[strconv.FormatInt(t.RepoID, 10)+"#"+strconv.Itoa(t.Number)]; ok {
			res.Title, res.URL = p.Title, p.URL
		}
		if !v.CanAct(ctx, t.RepoID) {
			res.Msg = "You need write access to this repository."
			continue
		}
		m := method
		if !pulls.ValidMethod(m) {
			m = t.DefaultMethod
		}
		byRepo[repo.ID] = append(byRepo[repo.ID], mergeJob{idx: i, repo: repo, target: t, method: m})
	}

	var gh *github.Client
	if len(byRepo) > 0 {
		var err error
		if gh, err = s.viewerGitHub(ctx, v); err != nil {
			if ctx.Err() != nil {
				return
			}
			w.Header().Set("HX-Redirect", "/login?next="+url.QueryEscape("/pulls"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	// Finish what was started even if the browser goes away.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	action := "merge-pr"
	if auto {
		action = "auto-merge-pr"
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, jobs := range byRepo {
		slices.SortFunc(jobs, func(a, b mergeJob) int { return cmp.Compare(a.target.Number, b.target.Number) })
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			for _, j := range jobs {
				var err error
				if auto {
					err = s.Pulls.EnableAutoMerge(work, gh, j.repo, j.target, j.method)
				} else {
					err = s.Pulls.Merge(work, gh, j.repo, j.target, j.method)
				}
				s.audit(work, v, action, j.repo.FullName, int64(j.target.Number), err)
				res := &results[j.idx]
				res.OK = err == nil
				if err != nil {
					res.Msg = pullErrMessage(err)
				}
			}
		})
	}
	wg.Wait()
	s.prCache.drop(v.User.ID)

	ok := 0
	for _, res := range results {
		if res.OK {
			ok++
		}
	}
	verb := "Merged"
	if auto {
		verb = "Enabled auto-merge on"
	}
	summary := verb + " " + strconv.Itoa(ok) + " of " + plural(len(results), "pull request", "pull requests") + "."
	if s.Demo {
		summary += " (demo mode: nothing was sent to GitHub)"
	}
	kind := "ok"
	if ok < len(results) {
		kind = "error"
	}
	b, _ := json.Marshal(map[string]any{"toast": map[string]string{"kind": kind, "message": summary}, "pulls-changed": true})
	w.Header().Set("HX-Trigger", string(b))
	s.render(w, r, mergeResults(summary, results))
}

type pullDetailView struct {
	shell
	D      pulls.Detail
	Runs   []store.FeedRun
	CanAct bool
	Note   string
}

// pullTarget reads /pulls/{id}/{number} and loads the repo, if the viewer can see it.
func (s *Server) pullTarget(w http.ResponseWriter, r *http.Request, v *auth.Viewer) (store.Repo, int, bool) {
	if v.Kiosk != nil {
		http.NotFound(w, r)
		return store.Repo{}, 0, false
	}
	id, ok := pathID(r)
	number, err := strconv.Atoi(r.PathValue("number"))
	if !ok || err != nil || number <= 0 {
		http.NotFound(w, r)
		return store.Repo{}, 0, false
	}
	if visible, _ := s.Store.CanSeeRepo(r.Context(), v.Scope, id); !visible {
		http.NotFound(w, r)
		return store.Repo{}, 0, false
	}
	repo, err := s.Store.GetRepo(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return store.Repo{}, 0, false
	}
	return repo, number, true
}

// headRuns lists the workflow runs on a pull request's head commit, from the local database.
func (s *Server) headRuns(ctx context.Context, v *auth.Viewer, repoID int64, sha string) ([]store.FeedRun, error) {
	return s.Store.Feed(ctx, store.FeedFilter{Scope: v.Scope, RepoID: repoID, HeadSHA: sha,
		ShowBots: true, ShowForks: true, ShowArchived: true, Limit: 50}, s.Now().Add(-s.StuckThreshold))
}

func (s *Server) pullDetail(w http.ResponseWriter, r *http.Request, v *auth.Viewer) {
	repo, number, ok := s.pullTarget(w, r, v)
	if !ok {
		return
	}
	ctx := r.Context()
	gh, err := s.viewerGitHub(ctx, v)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		login := "/login?next=" + url.QueryEscape(r.URL.Path)
		if isHTMX(r) {
			w.Header().Set("HX-Redirect", login)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, login, http.StatusFound)
		return
	}
	d, err := s.Pulls.Detail(ctx, gh, repo, number)
	if err != nil && (errors.Is(err, context.Canceled) || ctx.Err() != nil) {
		return
	}
	pv := pullDetailView{shell: s.shell(r, v, "pulls", repo.FullName+"#"+strconv.Itoa(number)), D: d, CanAct: v.CanAct(ctx, repo.ID)}
	switch {
	case errors.Is(err, pulls.ErrNotFound):
		http.NotFound(w, r)
		return
	case err != nil && d.Number == 0:
		s.Log.Warn("read pull request", "repo", repo.FullName, "number", number, "err", err)
		toast(w, "error", pullErrMessage(err))
		http.Error(w, "Couldn't read this pull request from GitHub: "+pullErrMessage(err), http.StatusBadGateway)
		return
	case err != nil:
		s.Log.Warn("read pull request", "repo", repo.FullName, "number", number, "err", err)
		pv.Note = pullNote(err)
	}
	if pv.Runs, err = s.headRuns(ctx, v, repo.ID, d.HeadSHA); err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return
		}
		s.fail(w, err)
		return
	}
	s.render(w, r, pullDetailPage(pv))
}

// pullRunsFragment re-renders a pull request's runs when a run changes; it reads only the local database.
func (s *Server) pullRunsFragment(w http.ResponseWriter, r *http.Request, v *auth.Viewer) {
	repo, _, ok := s.pullTarget(w, r, v)
	if !ok {
		return
	}
	sha := r.URL.Query().Get("sha")
	if len(sha) != 40 || strings.Trim(sha, "0123456789abcdef") != "" {
		http.Error(w, "Bad commit.", http.StatusBadRequest)
		return
	}
	runs, err := s.headRuns(r.Context(), v, repo.ID, sha)
	if err != nil {
		if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
			return
		}
		s.fail(w, err)
		return
	}
	s.render(w, r, recentList(runs, s.Now()))
}
