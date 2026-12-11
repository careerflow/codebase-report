package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"
)

// PRStats are pull request counts read from GitHub. Only numbers are kept: no
// titles, descriptions, comments or people.
type PRStats struct {
	Repo               string       `json:"repository"`
	Opened             int          `json:"opened"`
	Merged             int          `json:"merged"`
	ClosedUnmerged     int          `json:"closed_without_merge"`
	Open               int          `json:"still_open"`
	Reviewed           int          `json:"reviewed_by_someone_else"`
	MergedReviewed     int          `json:"merged_after_review"`
	MedianHoursToMerge float64      `json:"median_hours_to_merge"`
	PerMonth           []MonthCount `json:"opened_per_month,omitempty"`
	Truncated          bool         `json:"truncated,omitempty"`

	// Averages over closed pull requests (merged or closed without merging).
	// Comments are conversation comments plus inline review comments.
	Closed            int     `json:"closed_total"`
	AvgCommentsClosed float64 `json:"avg_comments_per_closed_pr"`
	AvgReviewsClosed  float64 `json:"avg_reviews_per_closed_pr"`

	Issues     *IssueStats `json:"issues,omitempty"`
	IssuesNote string      `json:"issues_note,omitempty"`
}

// IssueStats are issue counts. No titles, text or people are kept.
type IssueStats struct {
	Opened             int          `json:"opened"`
	Open               int          `json:"still_open"`
	Closed             int          `json:"closed"`
	MedianHoursToClose float64      `json:"median_hours_to_close"`
	AvgCommentsClosed  float64      `json:"avg_comments_per_closed_issue"`
	PerMonth           []MonthCount `json:"opened_per_month,omitempty"`
	Truncated          bool         `json:"truncated,omitempty"`
}

var githubRemote = regexp.MustCompile(`[:/]([^/:\s]+)/([^/\s]+?)(?:\.git)?/?$`)

// detectGitHubRepo reads the origin remote of the scanned folder.
func detectGitHubRepo(root string) string {
	out, err := exec.Command("git", "-C", root, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	url := strings.TrimSpace(string(out))
	if !strings.Contains(strings.ToLower(url), "github") {
		return ""
	}
	if m := githubRemote.FindStringSubmatch(url); m != nil {
		return m[1] + "/" + m[2]
	}
	return ""
}

// githubToken finds a token without asking the seller to type one: the token
// they give, then GITHUB_TOKEN / GH_TOKEN, then their GitHub CLI login.
func githubToken(given string) string {
	if t := strings.TrimSpace(given); t != "" {
		return t
	}
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if t := strings.TrimSpace(os.Getenv(k)); t != "" {
			return t
		}
	}
	if out, err := exec.Command(ghCommand, "auth", "token").Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	return ""
}

// ghCommand is the GitHub CLI program name; tests point it at a name that does not exist.
var ghCommand = "gh"

func githubBase() string {
	if b := os.Getenv("CODEBASE_REPORT_GITHUB_API_BASE"); b != "" {
		return strings.TrimRight(b, "/")
	}
	return "https://api.github.com"
}

const prQuery = `query($owner:String!,$name:String!,$after:String){repository(owner:$owner,name:$name){
pullRequests(first:100,after:$after,orderBy:{field:CREATED_AT,direction:ASC}){
pageInfo{hasNextPage endCursor}
nodes{state createdAt mergedAt author{login} comments{totalCount}
reviews(first:30){totalCount nodes{author{login}}}
reviewThreads(first:50){nodes{comments{totalCount}}}}}}}`

const issueQuery = `query($owner:String!,$name:String!,$after:String){repository(owner:$owner,name:$name){
issues(first:100,after:$after,orderBy:{field:CREATED_AT,direction:ASC}){
pageInfo{hasNextPage endCursor}
nodes{state createdAt closedAt comments{totalCount}}}}}`

type prPage struct {
	Data struct {
		Repository *struct {
			PullRequests struct {
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []struct {
					State     string     `json:"state"`
					CreatedAt time.Time  `json:"createdAt"`
					MergedAt  *time.Time `json:"mergedAt"`
					Author    *struct {
						Login string `json:"login"`
					} `json:"author"`
					Comments struct {
						TotalCount int `json:"totalCount"`
					} `json:"comments"`
					Reviews struct {
						TotalCount int `json:"totalCount"`
						Nodes      []struct {
							Author *struct {
								Login string `json:"login"`
							} `json:"author"`
						} `json:"nodes"`
					} `json:"reviews"`
					ReviewThreads struct {
						Nodes []struct {
							Comments struct {
								TotalCount int `json:"totalCount"`
							} `json:"comments"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"nodes"`
			} `json:"pullRequests"`
		} `json:"repository"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

var prCache = map[string]*PRStats{} // the page runs the report twice; ask GitHub once

// ReadPullRequests counts a repository's pull requests with the GitHub GraphQL API.
func ReadPullRequests(ctx context.Context, repo, token string) (*PRStats, error) {
	if c := prCache[repo]; c != nil {
		return c, nil
	}
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" {
		return nil, fmt.Errorf("repository must look like owner/name")
	}
	if token == "" {
		return nil, fmt.Errorf("no GitHub login or token found")
	}
	st := &PRStats{Repo: repo}
	client := &http.Client{Timeout: 60 * time.Second}
	months := map[string]int{}
	var hours []float64
	commentSum, reviewSum := 0, 0
	after := ""
	for page := 0; ; page++ {
		if page >= 300 {
			st.Truncated = true
			break
		}
		vars := map[string]any{"owner": owner, "name": name}
		if after != "" {
			vars["after"] = after
		}
		body, _ := json.Marshal(map[string]any{"query": prQuery, "variables": vars})
		req, _ := http.NewRequestWithContext(ctx, "POST", githubBase()+"/graphql", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "codebase-report")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		switch {
		case resp.StatusCode == 401:
			return nil, fmt.Errorf("GitHub did not accept the token")
		case resp.StatusCode >= 400:
			return nil, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
		}
		var p prPage
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("unreadable answer from GitHub")
		}
		if len(p.Errors) > 0 {
			return nil, fmt.Errorf("GitHub: %s", truncate(p.Errors[0].Message, 160))
		}
		if p.Data.Repository == nil {
			return nil, fmt.Errorf("GitHub could not find %s (check the name and that the token can read it)", repo)
		}
		for _, n := range p.Data.Repository.PullRequests.Nodes {
			st.Opened++
			months[n.CreatedAt.UTC().Format("2006-01")]++
			merged := n.MergedAt != nil
			switch {
			case merged:
				st.Merged++
				hours = append(hours, n.MergedAt.Sub(n.CreatedAt).Hours())
			case n.State == "OPEN":
				st.Open++
			default:
				st.ClosedUnmerged++
			}
			if merged || n.State != "OPEN" {
				st.Closed++
				inline := 0
				for _, th := range n.ReviewThreads.Nodes {
					inline += th.Comments.TotalCount
				}
				commentSum += n.Comments.TotalCount + inline
				reviewSum += n.Reviews.TotalCount
			}
			reviewed := false
			for _, rv := range n.Reviews.Nodes {
				if rv.Author != nil && (n.Author == nil || rv.Author.Login != n.Author.Login) {
					reviewed = true
					break
				}
			}
			if reviewed {
				st.Reviewed++
				if merged {
					st.MergedReviewed++
				}
			}
		}
		pi := p.Data.Repository.PullRequests.PageInfo
		if !pi.HasNextPage {
			break
		}
		after = pi.EndCursor
	}
	if len(hours) > 0 {
		sort.Float64s(hours)
		st.MedianHoursToMerge = round2(hours[len(hours)/2])
	}
	for m, n := range months {
		st.PerMonth = append(st.PerMonth, MonthCount{m, n})
	}
	sort.Slice(st.PerMonth, func(i, j int) bool { return st.PerMonth[i].Month < st.PerMonth[j].Month })
	if st.Closed > 0 {
		st.AvgCommentsClosed = round2(float64(commentSum) / float64(st.Closed))
		st.AvgReviewsClosed = round2(float64(reviewSum) / float64(st.Closed))
	}
	if is, err := readIssues(ctx, client, owner, name, token); err != nil {
		st.IssuesNote = "Issues were skipped: " + err.Error() + "."
	} else {
		st.Issues = is
	}
	prCache[repo] = st
	return st, nil
}

type issuePage struct {
	Data struct {
		Repository *struct {
			Issues struct {
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []struct {
					State     string     `json:"state"`
					CreatedAt time.Time  `json:"createdAt"`
					ClosedAt  *time.Time `json:"closedAt"`
					Comments  struct {
						TotalCount int `json:"totalCount"`
					} `json:"comments"`
				} `json:"nodes"`
			} `json:"issues"`
		} `json:"repository"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// readIssues counts a repository's issues. A repository with issues switched off
// simply has none.
func readIssues(ctx context.Context, client *http.Client, owner, name, token string) (*IssueStats, error) {
	is := &IssueStats{}
	months := map[string]int{}
	var hours []float64
	commentSum := 0
	after := ""
	for page := 0; ; page++ {
		if page >= 300 {
			is.Truncated = true
			break
		}
		vars := map[string]any{"owner": owner, "name": name}
		if after != "" {
			vars["after"] = after
		}
		body, _ := json.Marshal(map[string]any{"query": issueQuery, "variables": vars})
		req, _ := http.NewRequestWithContext(ctx, "POST", githubBase()+"/graphql", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "codebase-report")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
		}
		var p issuePage
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("unreadable answer from GitHub")
		}
		if len(p.Errors) > 0 {
			return nil, fmt.Errorf("GitHub: %s", truncate(p.Errors[0].Message, 160))
		}
		if p.Data.Repository == nil {
			return nil, fmt.Errorf("GitHub could not read the issues")
		}
		for _, n := range p.Data.Repository.Issues.Nodes {
			is.Opened++
			months[n.CreatedAt.UTC().Format("2006-01")]++
			if n.State == "OPEN" {
				is.Open++
				continue
			}
			is.Closed++
			commentSum += n.Comments.TotalCount
			if n.ClosedAt != nil {
				hours = append(hours, n.ClosedAt.Sub(n.CreatedAt).Hours())
			}
		}
		pi := p.Data.Repository.Issues.PageInfo
		if !pi.HasNextPage {
			break
		}
		after = pi.EndCursor
	}
	if len(hours) > 0 {
		sort.Float64s(hours)
		is.MedianHoursToClose = round2(hours[len(hours)/2])
	}
	if is.Closed > 0 {
		is.AvgCommentsClosed = round2(float64(commentSum) / float64(is.Closed))
	}
	for m, n := range months {
		is.PerMonth = append(is.PerMonth, MonthCount{m, n})
	}
	sort.Slice(is.PerMonth, func(i, j int) bool { return is.PerMonth[i].Month < is.PerMonth[j].Month })
	return is, nil
}
