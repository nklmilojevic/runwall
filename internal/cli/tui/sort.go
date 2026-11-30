package tui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nklmilojevic/runwall/internal/cli/ghclient"
)

// visiblePRs filters and sorts PRs for display according to drafts/ready/kritika toggles, search text, and sort rules.
func visiblePRs(prs []ghclient.PR, showDrafts, readyOnly, kritikaOnly, draftsLast bool, search, sortCol, sortOrder string) []ghclient.PR {
	q := strings.ToLower(strings.TrimSpace(search))
	out := make([]ghclient.PR, 0, len(prs))
	for _, pr := range prs {
		if pr.Draft && !showDrafts && pr.IsOpen() {
			continue
		}
		if readyOnly && !pr.Ready() {
			continue
		}
		if kritikaOnly && !pr.KritikaPass() {
			continue
		}
		if q != "" && !prMatchesSearch(pr, q) {
			continue
		}
		out = append(out, pr)
	}
	desc := sortOrder == "desc"
	slices.SortFunc(out, func(a, b ghclient.PR) int {
		// Closed and merged PRs always group below open ones.
		if a.IsOpen() != b.IsOpen() {
			if a.IsOpen() {
				return -1
			}
			return 1
		}
		// Optional: drafts sink below ready/open PRs.
		if draftsLast && a.IsOpen() && a.Draft != b.Draft {
			if a.Draft {
				return 1
			}
			return -1
		}
		c := comparePRColumn(a, b, sortCol)
		if desc {
			c = -c
		}
		if c != 0 {
			return c
		}
		// Tie-breakers: updated descending, then repo#number.
		if t := b.UpdatedAt.Compare(a.UpdatedAt); t != 0 {
			return t
		}
		return cmp.Or(cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Number, b.Number))
	})
	return out
}

func prMatchesSearch(pr ghclient.PR, q string) bool {
	if strings.Contains(strings.ToLower(pr.Title), q) ||
		strings.Contains(strings.ToLower(pr.Repo), q) ||
		strings.Contains(strings.ToLower(pr.Author), q) ||
		strings.Contains(strings.ToLower(pr.HeadRef), q) ||
		strings.Contains(strings.ToLower(pr.BaseRef), q) ||
		strings.Contains(strconv.Itoa(pr.Number), q) ||
		strings.Contains(strings.ToLower(pr.StatusLabel()), q) {
		return true
	}
	for _, l := range pr.Labels {
		if strings.Contains(strings.ToLower(l), q) {
			return true
		}
	}
	return false
}

func comparePRColumn(a, b ghclient.PR, col string) int {
	switch col {
	case "approved":
		return cmp.Compare(approvalRank(a), approvalRank(b))
	case "author":
		return strings.Compare(strings.ToLower(a.Author), strings.ToLower(b.Author))
	case "repo":
		return strings.Compare(strings.ToLower(a.Repo), strings.ToLower(b.Repo))
	case "id":
		return cmp.Compare(a.Number, b.Number)
	case "title":
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	case "ci":
		return cmp.Compare(a.CISeverity(), b.CISeverity())
	case "kritika":
		return cmp.Compare(kritikaRank(a), kritikaRank(b))
	case "state", "status":
		return strings.Compare(a.StatusLabel(), b.StatusLabel())
	case "assigned":
		return strings.Compare(strings.ToLower(firstOrEmpty(a.Assignees)), strings.ToLower(firstOrEmpty(b.Assignees)))
	case "approver":
		return strings.Compare(strings.ToLower(firstOrEmpty(a.Approvers)), strings.ToLower(firstOrEmpty(b.Approvers)))
	case "reviewer":
		return strings.Compare(strings.ToLower(firstOrEmpty(a.Reviewers)), strings.ToLower(firstOrEmpty(b.Reviewers)))
	case "merged_by":
		return strings.Compare(strings.ToLower(a.MergedBy), strings.ToLower(b.MergedBy))
	case "age":
		// Older PR has earlier CreatedAt; ascending age = newest first, descending age = oldest first.
		return b.CreatedAt.Compare(a.CreatedAt)
	case "diff":
		return cmp.Compare(a.Additions+a.Deletions, b.Additions+b.Deletions)
	case "branch":
		return strings.Compare(strings.ToLower(a.HeadRef), strings.ToLower(b.HeadRef))
	default: // "updated"
		return a.UpdatedAt.Compare(b.UpdatedAt)
	}
}

func approvalRank(pr ghclient.PR) int {
	switch {
	case pr.ReviewDecision == "APPROVED" || len(pr.Approvers) > 0:
		return 2
	case pr.ReviewDecision == "CHANGES_REQUESTED":
		return 0
	default:
		return 1
	}
}

func kritikaRank(pr ghclient.PR) int {
	if pr.Kritika == nil {
		return -1
	}
	score := pr.Kritika.Score * 2
	if pr.KritikaCurrent() {
		score++
	}
	return score
}

func firstOrEmpty(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

// visibleRuns filters and sorts Actions runs for display.
func visibleRuns(runs []ghclient.Run, search, sortCol, sortOrder string) []ghclient.Run {
	q := strings.ToLower(strings.TrimSpace(search))
	out := make([]ghclient.Run, 0, len(runs))
	for _, r := range runs {
		if q != "" && !runMatchesSearch(r, q) {
			continue
		}
		out = append(out, r)
	}
	desc := sortOrder == "desc"
	slices.SortFunc(out, func(a, b ghclient.Run) int {
		c := compareRunColumn(a, b, sortCol)
		if desc {
			c = -c
		}
		if c != 0 {
			return c
		}
		if t := b.UpdatedAt.Compare(a.UpdatedAt); t != 0 {
			return t
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return out
}

func runMatchesSearch(r ghclient.Run, q string) bool {
	return strings.Contains(strings.ToLower(r.Title), q) ||
		strings.Contains(strings.ToLower(r.Repo), q) ||
		strings.Contains(strings.ToLower(r.WorkflowName), q) ||
		strings.Contains(strings.ToLower(r.HeadBranch), q) ||
		strings.Contains(strings.ToLower(r.Actor), q) ||
		strings.Contains(strings.ToLower(r.Event), q) ||
		strings.Contains(strings.ToLower(r.Status), q) ||
		strings.Contains(strings.ToLower(r.Conclusion), q) ||
		strings.Contains(strconv.Itoa(r.RunNumber), q)
}

func compareRunColumn(a, b ghclient.Run, col string) int {
	switch col {
	case "status":
		return cmp.Compare(a.Severity(), b.Severity())
	case "repo":
		return strings.Compare(strings.ToLower(a.Repo), strings.ToLower(b.Repo))
	case "workflow":
		return strings.Compare(strings.ToLower(a.WorkflowName), strings.ToLower(b.WorkflowName))
	case "id":
		return cmp.Compare(a.RunNumber, b.RunNumber)
	case "branch":
		return strings.Compare(strings.ToLower(a.HeadBranch), strings.ToLower(b.HeadBranch))
	case "title":
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	case "actor":
		return strings.Compare(strings.ToLower(a.Actor), strings.ToLower(b.Actor))
	case "event":
		return strings.Compare(strings.ToLower(a.Event), strings.ToLower(b.Event))
	case "duration":
		return cmp.Compare(a.DurationSecs, b.DurationSecs)
	case "age":
		return b.CreatedAt.Compare(a.CreatedAt)
	default: // "updated"
		return a.UpdatedAt.Compare(b.UpdatedAt)
	}
}
