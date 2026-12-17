package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Inputs are facts only the seller knows. They are typed into the page or passed as flags.
type Inputs struct {
	Description string `json:"description,omitempty"`
	DomainTags  string `json:"domain_tags,omitempty"`
	Scope       string `json:"scope,omitempty"`
	RepoCount   int    `json:"repo_count,omitempty"`
	Exclusivity string `json:"exclusivity,omitempty"`
	Price       string `json:"price_usd,omitempty"`
	Notes       string `json:"notes,omitempty"`
	CompanyType string `json:"company_type,omitempty"`
	Industry    string `json:"industry,omitempty"`
	Region      string `json:"region,omitempty"`
	RightsBasis string `json:"rights_basis,omitempty"`
	// ShareDocs: the seller agreed to show README text (cleaned, short) to their own coding agent.
	ShareDocs bool `json:"share_readme_text,omitempty"`
	// ShareSample: the seller agreed that about 10% of the counted files (their contents) go in the zip.
	ShareSample bool `json:"share_sample_files,omitempty"`
}

type NamedCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Analytics holds numbers worked out from the scan. Nothing here is source code.
type Analytics struct {
	SourceTokens       int          `json:"source_tokens_estimate"`
	HistoryTokens      int          `json:"git_history_tokens_estimate"`
	TokenNote          string       `json:"token_note"`
	CommentRatio       float64      `json:"comment_to_code_ratio"`
	AvgFileLines       int          `json:"average_source_file_lines"`
	MedianFileLines    int          `json:"median_source_file_lines"`
	LargestFiles       []NamedCount `json:"largest_source_files"`
	TopFolders         []NamedCount `json:"top_folders_by_code_lines"`
	FileSizes          []NamedCount `json:"source_file_size_buckets"`
	Hotspots           []NamedCount `json:"most_changed_files"`
	Last12Months       int          `json:"commits_last_12_months"`
	Previous12Months   int          `json:"commits_previous_12_months"`
	AvgCommitsPerMonth float64      `json:"average_commits_per_active_month"`
	ActiveMonths       int          `json:"active_months"`
	AgeYears           float64      `json:"history_span_years"`
	Trend              string       `json:"recent_trend,omitempty"`
	Status             string       `json:"maintenance_status,omitempty"`
	RuntimeDeps        int          `json:"runtime_dependencies"`
	DevDeps            int          `json:"dev_dependencies"`
	CoveragePct        *float64     `json:"test_coverage_pct,omitempty"`
	CoverageSource     string       `json:"test_coverage_source,omitempty"`
	HistoryComplete    string       `json:"git_history_completeness"`
	CIOnPRs            string       `json:"ci_on_prs"`
}

const bytesPerToken = 4.0 // rough rule for English and code; no tokenizer is bundled

func isSourceKind(k string) bool { return k == kindCode || k == kindMarkup || k == kindConfig }

// BuildAnalytics works out the extra numbers. git may be nil.
func BuildAnalytics(root string, r *Report) *Analytics {
	a := &Analytics{HistoryComplete: "unknown"}
	var lens []int
	var srcTokens int
	folders := map[string]int{}
	type fl struct {
		p string
		n int
	}
	var big []fl
	buckets := []NamedCount{{"under 50 lines", 0}, {"50 to 199", 0}, {"200 to 499", 0}, {"500 to 999", 0}, {"1,000 or more", 0}}
	for _, f := range r.Files {
		if !isSourceKind(f.Kind) {
			continue
		}
		srcTokens += f.Tokens
		if f.Kind != kindCode {
			continue
		}
		lens = append(lens, f.Lines)
		big = append(big, fl{f.Path, f.Lines})
		top := "(root)"
		if i := strings.Index(f.Path, "/"); i > 0 {
			top = f.Path[:i]
		}
		folders[top] += f.Code
		switch {
		case f.Lines < 50:
			buckets[0].Count++
		case f.Lines < 200:
			buckets[1].Count++
		case f.Lines < 500:
			buckets[2].Count++
		case f.Lines < 1000:
			buckets[3].Count++
		default:
			buckets[4].Count++
		}
	}
	a.SourceTokens = srcTokens
	a.FileSizes = buckets
	if len(lens) > 0 {
		sort.Ints(lens)
		sum := 0
		for _, n := range lens {
			sum += n
		}
		a.AvgFileLines, a.MedianFileLines = sum/len(lens), lens[len(lens)/2]
	}
	if r.Totals.Code > 0 {
		a.CommentRatio = float64(r.Totals.Comment) / float64(r.Totals.Code)
	}
	sort.Slice(big, func(i, j int) bool { return big[i].n > big[j].n })
	for i := 0; i < len(big) && i < 10; i++ {
		a.LargestFiles = append(a.LargestFiles, NamedCount{big[i].p, big[i].n})
	}
	for k, v := range folders {
		a.TopFolders = append(a.TopFolders, NamedCount{k, v})
	}
	sort.Slice(a.TopFolders, func(i, j int) bool {
		if a.TopFolders[i].Count != a.TopFolders[j].Count {
			return a.TopFolders[i].Count > a.TopFolders[j].Count
		}
		return a.TopFolders[i].Name < a.TopFolders[j].Name
	})
	if len(a.TopFolders) > 8 {
		a.TopFolders = a.TopFolders[:8]
	}
	for _, d := range r.Dependencies {
		if d.Dev {
			a.DevDeps++
		} else {
			a.RuntimeDeps++
		}
	}
	a.CIOnPRs = ciOnPRs(r.Files)
	if pct, src, ok := readCoverage(root); ok {
		a.CoveragePct, a.CoverageSource = &pct, src
	}
	a.TokenNote = "Token counts are estimates (about 4 bytes per token, indentation ignored), not an exact tokenizer count."

	if g := r.Git; g != nil {
		activity(a, g)
		churn := readGitExtra(root, a)
		have := map[string]bool{}
		for _, f := range r.Files {
			have[f.Path] = true
		}
		var hs []NamedCount
		for p, n := range churn {
			if have[p] {
				hs = append(hs, NamedCount{p, n})
			}
		}
		sort.Slice(hs, func(i, j int) bool {
			if hs[i].Count != hs[j].Count {
				return hs[i].Count > hs[j].Count
			}
			return hs[i].Name < hs[j].Name
		})
		if len(hs) > 12 {
			hs = hs[:12]
		}
		a.Hotspots = hs
	}
	return a
}

func activity(a *Analytics, g *GitStats) {
	now := time.Now().UTC()
	cut12 := now.AddDate(-1, 0, 0).Format("2006-01")
	cut24 := now.AddDate(-2, 0, 0).Format("2006-01")
	cut6 := now.AddDate(0, -6, 0).Format("2006-01")
	cut12b := now.AddDate(0, -12, 0).Format("2006-01")
	var r6, p6 int
	for _, m := range g.CommitsPerMonth {
		a.ActiveMonths++
		switch {
		case m.Month > cut12:
			a.Last12Months += m.Commits
		case m.Month > cut24:
			a.Previous12Months += m.Commits
		}
		if m.Month > cut6 {
			r6 += m.Commits
		} else if m.Month > cut12b {
			p6 += m.Commits
		}
	}
	if a.ActiveMonths > 0 {
		a.AvgCommitsPerMonth = float64(g.Commits) / float64(a.ActiveMonths)
	}
	f, err1 := time.Parse("2006-01-02", g.FirstCommit)
	l, err2 := time.Parse("2006-01-02", g.LastCommit)
	if err1 == nil && err2 == nil {
		a.AgeYears = math.Round(l.Sub(f).Hours()/24/365.25*10) / 10
		months := int(now.Sub(l).Hours() / 24 / 30)
		switch {
		case months <= 3:
			a.Status = "Active (last commit within 3 months)"
		case months <= 12:
			a.Status = "Slowing (last commit 3 to 12 months ago)"
		default:
			a.Status = "Dormant (no commits for over a year)"
		}
	}
	switch {
	case p6 == 0 && r6 == 0:
		a.Trend = "No commits in the last 12 months"
	case p6 == 0:
		a.Trend = "New activity in the last 6 months"
	case float64(r6) >= 1.2*float64(p6):
		a.Trend = "Rising: more commits in the last 6 months than the 6 before"
	case float64(r6) <= 0.8*float64(p6):
		a.Trend = "Falling: fewer commits in the last 6 months than the 6 before"
	default:
		a.Trend = "Steady"
	}
}

// readGitExtra measures history size and file churn with the git command. It
// reads names and sizes only; no diff text is kept.
func readGitExtra(root string, a *Analytics) map[string]int {
	git := func(ctx context.Context, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if out, err := git(ctx, "rev-parse", "--is-shallow-repository").Output(); err == nil && strings.TrimSpace(string(out)) == "true" {
		a.HistoryComplete = "partial"
	} else if err == nil {
		a.HistoryComplete = "full"
	}
	// File churn.
	churn := map[string]int{}
	if out, err := git(ctx, "log", "--no-color", "--relative", "--name-only", "--format=").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				churn[filepath.ToSlash(line)]++
			}
		}
	}
	// History size: everything a buyer would receive (messages and diffs), counted as it streams past.
	cmd := git(ctx, "log", "--no-color", "--relative", "-p", "--no-ext-diff")
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return churn
	}
	n, _ := io.Copy(io.Discard, pipe)
	if err := cmd.Wait(); err != nil {
		a.TokenNote += " History size could not be measured in time."
		return churn
	}
	a.HistoryTokens = int(math.Round(float64(n) / bytesPerToken))
	return churn
}

// ciOnPRs says whether CI is set up to run on pull requests.
func ciOnPRs(files []*FileInfo) string {
	found := false
	for _, f := range files {
		switch {
		case strings.HasPrefix(f.Path, ".github/workflows/") && (strings.HasSuffix(f.Path, ".yml") || strings.HasSuffix(f.Path, ".yaml")):
			found = true
			if data, err := os.ReadFile(f.abs); err == nil && bytes.Contains(data, []byte("pull_request")) {
				return "yes"
			}
		case path.Base(f.Path) == ".gitlab-ci.yml", strings.HasPrefix(f.Path, ".circleci/"), path.Base(f.Path) == ".travis.yml",
			path.Base(f.Path) == "bitbucket-pipelines.yml", path.Base(f.Path) == "azure-pipelines.yml":
			return "yes" // these run on every pushed branch, pull requests included
		case path.Base(f.Path) == "Jenkinsfile":
			found = true
		}
	}
	if found {
		return "unclear"
	}
	return "no"
}

var (
	reRate  = regexp.MustCompile(`line-rate="([0-9.]+)"`)
	reCover = regexp.MustCompile(`(?m)^(?:\S.*):\d+\.\d+,\d+\.\d+ (\d+) (\d+)$`)
)

// readCoverage looks for a coverage report the project already has. It only reads
// the percentage; it never creates one.
func readCoverage(root string) (float64, string, bool) {
	names := []string{"coverage.xml", "cobertura.xml", "lcov.info", "coverage-summary.json", "coverage.json", "coverage.out", "cover.out"}
	for _, dir := range []string{"", "coverage", "reports", "build/reports", "target/site"} {
		for _, n := range names {
			p := filepath.Join(root, dir, n)
			data, err := os.ReadFile(p)
			if err != nil || len(data) == 0 {
				continue
			}
			src := filepath.ToSlash(filepath.Join(dir, n))
			switch n {
			case "coverage.xml", "cobertura.xml":
				head := data
				if len(head) > 4000 {
					head = head[:4000]
				}
				if m := reRate.FindSubmatch(head); m != nil {
					v, _ := strconv.ParseFloat(string(m[1]), 64)
					return round2(v * 100), src, true
				}
			case "lcov.info":
				var found, hit int
				for _, l := range strings.Split(string(data), "\n") {
					if v, ok := strings.CutPrefix(strings.TrimSpace(l), "LF:"); ok {
						x, _ := strconv.Atoi(v)
						found += x
					} else if v, ok := strings.CutPrefix(strings.TrimSpace(l), "LH:"); ok {
						x, _ := strconv.Atoi(v)
						hit += x
					}
				}
				if found > 0 {
					return round2(100 * float64(hit) / float64(found)), src, true
				}
			case "coverage-summary.json":
				var s struct {
					Total struct {
						Lines struct {
							Pct float64 `json:"pct"`
						} `json:"lines"`
					} `json:"total"`
				}
				if json.Unmarshal(data, &s) == nil && s.Total.Lines.Pct > 0 {
					return s.Total.Lines.Pct, src, true
				}
			case "coverage.json":
				var s struct {
					Totals struct {
						Pct float64 `json:"percent_covered"`
					} `json:"totals"`
				}
				if json.Unmarshal(data, &s) == nil && s.Totals.Pct > 0 {
					return round2(s.Totals.Pct), src, true
				}
			default: // Go cover profile
				var total, covered int
				for _, m := range reCover.FindAllStringSubmatch(string(data), -1) {
					n, _ := strconv.Atoi(m[1])
					c, _ := strconv.Atoi(m[2])
					total += n
					if c > 0 {
						covered += n
					}
				}
				if total > 0 {
					return round2(100 * float64(covered) / float64(total)), src, true
				}
			}
		}
	}
	return 0, "", false
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }
