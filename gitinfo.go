package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

type MonthCount struct {
	Month   string `json:"month"`
	Commits int    `json:"commits"`
}

type Contributor struct {
	ID      string  `json:"id"`
	Name    string  `json:"name,omitempty"`
	Commits int     `json:"commits"`
	Share   float64 `json:"share"`
}

type GitStats struct {
	FirstCommit      string        `json:"first_commit"`
	LastCommit       string        `json:"last_commit"`
	Commits          int           `json:"commits"`
	Contributors     int           `json:"contributors"`
	ActiveLast90Days int           `json:"active_contributors_last_90_days"`
	BusFactor        int           `json:"bus_factor"`
	Branches         int           `json:"branches"`
	Tags             int           `json:"tags"`
	CommitsPerMonth  []MonthCount  `json:"commits_per_month"`
	TopContributors  []Contributor `json:"top_contributors"`

	MainBranch          string       `json:"main_branch,omitempty"`
	CommitList          []CommitInfo `json:"commit_list,omitempty"`
	CommitListTruncated bool         `json:"commit_list_truncated,omitempty"`
	BranchList          []BranchInfo `json:"branch_list,omitempty"`
	BranchListTruncated bool         `json:"branch_list_truncated,omitempty"`
	TagList             []TagInfo    `json:"tag_list,omitempty"`

	// Evidence of AI coding assistance, from commit-message trailers only.
	AgentCommits      int          `json:"ai_assisted_commits"`
	AgentTools        []NamedCount `json:"ai_tools_seen,omitempty"`
	AutomationCommits int          `json:"automation_bot_commits"`
}

// ReadGit uses the git command on this machine. Emails never leave this function.
func ReadGit(root, salt string, includeNames, withMessages bool) (*GitStats, string) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, "Git history skipped: the git command is not installed on this machine."
	}
	git := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).Output()
		return string(out), err
	}
	if out, err := git("rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(out) != "true" {
		return nil, "Git history skipped: the folder is not a git repository."
	}
	log, err := git("log", "--no-color", "--format=%at%x1f%ae%x1f%an")
	if err != nil || strings.TrimSpace(log) == "" {
		return nil, "Git history skipped: the repository has no commits."
	}
	if salt == "" {
		b := make([]byte, 16)
		rand.Read(b)
		salt = hex.EncodeToString(b)
	}

	type person struct {
		name    string
		commits int
	}
	people := map[string]*person{}
	months := map[string]int{}
	active := map[string]bool{}
	cutoff := time.Now().AddDate(0, 0, -90).Unix()
	var first, last int64
	gs := &GitStats{}
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		f := strings.Split(line, "\x1f")
		if len(f) < 3 {
			continue
		}
		ts, _ := strconv.ParseInt(f[0], 10, 64)
		email := strings.ToLower(strings.TrimSpace(f[1]))
		p := people[email]
		if p == nil {
			p = &person{name: f[2]}
			people[email] = p
		}
		p.commits++
		gs.Commits++
		months[time.Unix(ts, 0).UTC().Format("2006-01")]++
		if first == 0 || ts < first {
			first = ts
		}
		if ts > last {
			last = ts
		}
		if ts >= cutoff {
			active[email] = true
		}
	}
	gs.FirstCommit = time.Unix(first, 0).UTC().Format("2006-01-02")
	gs.LastCommit = time.Unix(last, 0).UTC().Format("2006-01-02")
	gs.Contributors = len(people)
	gs.ActiveLast90Days = len(active)
	readAgentEvidence(git, gs)

	var list []Contributor
	for email, p := range people {
		h := sha256.Sum256([]byte(salt + email))
		c := Contributor{ID: "dev-" + hex.EncodeToString(h[:])[:8], Commits: p.commits,
			Share: float64(p.commits) / float64(gs.Commits)}
		if includeNames {
			c.Name = p.name
		}
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Commits > list[j].Commits })
	// Bus factor: fewest people who made half of all commits.
	sum := 0
	for _, c := range list {
		gs.BusFactor++
		sum += c.Commits
		if sum*2 >= gs.Commits {
			break
		}
	}
	if len(list) > 5 {
		list = list[:5]
	}
	gs.TopContributors = list

	for m, n := range months {
		gs.CommitsPerMonth = append(gs.CommitsPerMonth, MonthCount{m, n})
	}
	sort.Slice(gs.CommitsPerMonth, func(i, j int) bool { return gs.CommitsPerMonth[i].Month < gs.CommitsPerMonth[j].Month })

	if out, err := git("for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes"); err == nil {
		gs.Branches = countLines2(out)
	}
	if out, err := git("for-each-ref", "--format=%(refname)", "refs/tags"); err == nil {
		gs.Tags = countLines2(out)
	}
	readGitDetail(root, salt, withMessages, gs)
	return gs, ""
}

func countLines2(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	return len(strings.Split(s, "\n"))
}
