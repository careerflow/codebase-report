package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type DocInfo struct {
	Path    string `json:"path"`
	Lines   int    `json:"lines"`
	Summary string `json:"summary,omitempty"`

	abs   string
	bytes int64
}

type Report struct {
	Tool          string         `json:"tool"`
	Version       string         `json:"version"`
	GeneratedAt   string         `json:"generated_at"`
	Repository    string         `json:"repository"`
	Totals        Totals         `json:"totals"`
	Languages     []LangStat     `json:"languages"`
	Overview      string         `json:"overview,omitempty"`
	AIDomainTags  string         `json:"ai_domain_tags,omitempty"`
	Docs          []*DocInfo     `json:"docs"`
	RepoLicense   string         `json:"repository_license,omitempty"`
	Dependencies  []Dependency   `json:"dependencies"`
	Services      []Finding      `json:"external_services"`
	Hosts         []HostStat     `json:"hosts_referenced"`
	EnvVars       []string       `json:"environment_variables"`
	Stack         []Finding      `json:"frameworks_and_data_stores"`
	Git           *GitStats      `json:"git,omitempty"`
	PRs           *PRStats       `json:"pull_requests,omitempty"`
	Analytics     *Analytics     `json:"analytics,omitempty"`
	Qualification *Qualification `json:"buyer_token_check,omitempty"`
	FileSample    *FileSample    `json:"file_sample,omitempty"`
	Inventory     *InventoryRow  `json:"inventory_row,omitempty"`
	Quality       Quality        `json:"quality"`
	Secrets       SecretStats    `json:"secrets_check"`
	Files         []*FileInfo    `json:"files"`
	Linked        []LinkedRepo   `json:"linked_repositories,omitempty"`
	AgentFiles    []string       `json:"ai_coding_agent_files,omitempty"`
	Origin        *RepoMeta      `json:"github_repository,omitempty"`
	Folders       []FolderInfo   `json:"folders,omitempty"`
	SampleShare   *SampleShare   `json:"sample_files_shared,omitempty"`
	excerpts      []DocExcerpt
	AI            *AIUsage       `json:"ai,omitempty"`
	LeakCheck     string         `json:"leak_check"`
	Notes         []string       `json:"notes,omitempty"`

	inputs Inputs // seller-typed facts for the inventory row

	agentPrompt string // names-and-counts text a coding agent can answer (agent mode)
	outDir      string   // this repository's report folder
	samplePicks []string // files the agent chose for the shared sample
	askSample   bool     // the agent prompt asks for a SAMPLE choice
	codeRoot    string   // the code folder (never written to the report)
	ghStatus    string // agent mode: ok, skipped: ... or FAILED: ...
}

func BuildReport(root string, sc *Scanner, deps []Dependency, git *GitStats) *Report {
	r := &Report{
		Tool: "codebase-report", Version: version, GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Repository: filepath.Base(root), Totals: sc.Totals, Languages: languageStats(sc.Files),
		Dependencies: deps, Hosts: sc.Det.Hosts(), EnvVars: sc.Det.EnvVars(), Git: git,
		Quality: sc.Det.Quality(sc.Totals.Code), Secrets: sc.Det.Secrets(), RepoLicense: DetectLicense(root),
	}
	r.Services, r.Stack = sc.Det.Results()
	sort.Slice(sc.Files, func(i, j int) bool { return sc.Files[i].Path < sc.Files[j].Path })
	r.Files = sc.Files
	for _, f := range sc.Files {
		if f.Kind == kindDocs && f.Language != "Licence" && isRealDoc(f.Path) {
			r.Docs = append(r.Docs, &DocInfo{Path: f.Path, Lines: f.Lines, abs: f.abs, bytes: f.Bytes})
		}
	}
	// READMEs first, then shallowest paths.
	sort.SliceStable(r.Docs, func(i, j int) bool {
		ri := strings.HasPrefix(strings.ToLower(path.Base(r.Docs[i].Path)), "readme")
		rj := strings.HasPrefix(strings.ToLower(path.Base(r.Docs[j].Path)), "readme")
		if ri != rj {
			return ri
		}
		return strings.Count(r.Docs[i].Path, "/") < strings.Count(r.Docs[j].Path, "/")
	})
	if r.Totals.EnvFilesNotRead > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("%d .env file(s) were found and deliberately not opened, since they usually hold real secrets.", r.Totals.EnvFilesNotRead))
	}
	return r
}

// leakChecker finds and removes source lines inside report text. LeakIndex does it from
// an index built while scanning; hitLeak does it from the matches found by a second look
// at the files (see state.go).
type leakChecker interface {
	Find(text string) []string
	Redact(s string) (string, int)
}

// WriteReport runs the leak check, then writes report.md and report.json.
func WriteReport(r *Report, leak leakChecker, outDir string) error {
	removed := 0
	for _, f := range r.Files {
		var n int
		f.Purpose, n = leak.Redact(f.Purpose)
		removed += n
	}
	for _, d := range r.Docs {
		var n int
		d.Summary, n = leak.Redact(d.Summary)
		removed += n
	}
	var n int
	r.Overview, n = leak.Redact(r.Overview)
	removed += n
	if n > 0 {
		logf("      CHECK: %s: %d passage(s) of the description matched source lines and were cut out; reword that part so the description reads whole", r.Repository, n)
	}
	if r.Git != nil {
		for i := range r.Git.CommitList {
			var k int
			r.Git.CommitList[i].Subject, k = leak.Redact(r.Git.CommitList[i].Subject)
			removed += k
		}
	}

	row := BuildInventory(r, r.inputs)
	r.Inventory = &row

	r.LeakCheck = "Passed: no line of source code appears in this report."
	if removed > 0 {
		r.LeakCheck = fmt.Sprintf("Passed after removing %d passage(s) of AI text that matched source code.", removed)
	}
	md := renderMarkdown(r)
	jsonBytes, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	// Final check over everything, including non-AI fields. A source line that
	// is only a path, host or name the report lists on purpose (for example a
	// README line "src/api/") is not code, so it is not treated as a leak.
	ident := identifierText(r)
	findHits := func(s string) []string {
		var out []string
		for _, h := range leak.Find(s) {
			if strings.ContainsAny(h, " \t") || !strings.Contains(ident, h) {
				out = append(out, h)
			}
		}
		return out
	}
	csvText := string(inventoryCSV(*r.Inventory))
	var gitCSV string
	if r.Git != nil && len(r.Git.CommitList) > 0 {
		gitCSV = string(gitHistoryCSV(r.Git))
	}
	var sampleCSV string
	if r.FileSample != nil && len(r.FileSample.Files) > 0 {
		sampleCSV = string(fileSampleCSV(r.FileSample))
	}
	if hits := findHits(md); len(hits) > 0 {
		r.LeakCheck = fmt.Sprintf("Passed after removing %d passage(s) that matched source code.", removed+len(hits))
		md = renderMarkdown(r)
		js, _ := json.MarshalIndent(r, "", "  ")
		jsonText := string(js)
		for _, h := range hits {
			md = strings.ReplaceAll(md, h, "[removed: matched source code]")
			esc, _ := json.Marshal(h)
			jsonText = strings.ReplaceAll(jsonText, strings.Trim(string(esc), `"`), "[removed: matched source code]")
		}
		jsonBytes = []byte(jsonText)
		for _, h := range hits {
			csvText = strings.ReplaceAll(csvText, h, "[removed: matched source code]")
			gitCSV = strings.ReplaceAll(gitCSV, h, "[removed: matched source code]")
			sampleCSV = strings.ReplaceAll(sampleCSV, h, "[removed: matched source code]")
		}
		if len(findHits(md)) > 0 {
			return fmt.Errorf("leak check failed: source code still present in report; nothing was written")
		}
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(outDir, "report.md"), []byte(md)); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(outDir, "inventory-row.csv"), []byte(csvText)); err != nil {
		return err
	}
	if gitCSV != "" {
		if err := writeFileAtomic(filepath.Join(outDir, "git-history.csv"), []byte(gitCSV)); err != nil {
			return err
		}
	}
	if sampleCSV != "" {
		if err := writeFileAtomic(filepath.Join(outDir, "file-sample.csv"), []byte(sampleCSV)); err != nil {
			return err
		}
	}
	return writeFileAtomic(filepath.Join(outDir, "report.json"), jsonBytes)
}

// chartBlock writes a chart as a fenced block. Plain Markdown viewers show it as
// readable "label | value" lines; the PDF and the preview draw it.
func chartBlock(kind, title string, items []NamedCount) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "```chart %s\n%s\n", kind, title)
	for _, it := range items {
		fmt.Fprintf(&b, "%s | %d\n", strings.NewReplacer("|", "/", "\n", " ").Replace(it.Name), it.Count)
	}
	b.WriteString("```\n\n")
	return b.String()
}

// identifierText joins every name the tool itself lists: paths, hosts,
// environment variables, libraries and services.
func identifierText(r *Report) string {
	var b strings.Builder
	add := func(s string) { b.WriteString(s); b.WriteByte('\n') }
	for _, f := range r.Files {
		add(f.Path)
	}
	for _, d := range r.Docs {
		add(d.Path)
	}
	for _, h := range r.Hosts {
		add(h.Host)
	}
	for _, e := range r.EnvVars {
		add(e)
	}
	for _, d := range r.Dependencies {
		add(d.Name)
	}
	for _, f := range r.Services {
		add(f.Name)
	}
	for _, f := range r.Stack {
		add(f.Name)
	}
	return b.String()
}

func cell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\r", "")
	return strings.ReplaceAll(s, "\n", " ")
}

func pct(f float64) string {
	if f > 0 && f < 0.01 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", f*100)
}

func num(n int) string {
	s := fmt.Sprint(n)
	if n < 0 {
		return s
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func yesNo(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}

func renderMarkdown(r *Report) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# Codebase report: %s\n\n", r.Repository)
	holds := "This report holds counts, lists and summaries only, never source code."
	if r.SampleShare != nil && r.SampleShare.Files+len(r.SampleShare.DocFiles) > 0 {
		holds = "This report holds counts, lists and summaries only, never source code. The seller also chose to share a sample of files and the documentation; they sit in the sample folder of the zip and nowhere in this report."
	}
	w("Generated %s by codebase-report v%s. %s "+
		"Review it, remove anything you don't want to share, then send it.\n\n", r.GeneratedAt[:10], r.Version, holds)

	w("## Key facts\n\n| | |\n|---|---|\n")
	w("| Files | %s |\n| Lines of code | %s |\n", num(r.Totals.Files), num(r.Totals.Code))
	if sl, sf := sourceFigures(r); sf > 0 && (sf != r.Totals.Files || sl != r.Totals.Code) {
		w("| Source, markup and config only | %s files, %s lines of code (docs, data and other files left out) |\n", num(sf), num(sl))
	}
	var top []string
	for i, l := range r.Languages {
		if i == 3 {
			break
		}
		top = append(top, fmt.Sprintf("%s (%s)", l.Language, pct(l.Share)))
	}
	w("| Main languages | %s |\n", cell(strings.Join(top, ", ")))
	w("| Dependencies | %d |\n| External services | %d |\n", len(r.Dependencies), len(r.Services))
	if r.Git != nil {
		w("| Contributors | %d |\n| History | %s to %s, %s commits |\n", r.Git.Contributors, r.Git.FirstCommit, r.Git.LastCommit, num(r.Git.Commits))
	}
	if a := r.Analytics; a != nil {
		if bq := r.Qualification; bq != nil {
			w("| Tokens the buyer would count | %s (%.0f%% in languages they pay for) |\n", num(bq.CountedTokens), bq.SharePct)
		}
		if a.Status != "" {
			w("| Maintenance | %s |\n", cell(a.Status))
		}
		if a.CoveragePct != nil {
			w("| Test coverage | %.1f%% |\n", *a.CoveragePct)
		}
	}
	if r.RepoLicense != "" {
		w("| Licence | %s |\n", cell(r.RepoLicense))
	}
	w("\n")

	// 1. Size and languages
	w("## 1. Size and languages\n\n")
	w("%s files in %s folders, %.1f MB. %s lines in total: %s code, %s comments, %s blank.\n\n",
		num(r.Totals.Files), num(r.Totals.Folders), float64(r.Totals.Bytes)/(1<<20), num(r.Totals.Lines),
		num(r.Totals.Code), num(r.Totals.Comment), num(r.Totals.Blank))
	if r.Totals.SkippedBinary+r.Totals.SkippedLarge > 0 {
		w("Not counted: %d binary files and %d files over the size limit.\n\n", r.Totals.SkippedBinary, r.Totals.SkippedLarge)
	}
	if len(r.Languages) > 0 {
		w("| Language | Files | Lines of code | Share |\n|---|---:|---:|---:|\n")
		for _, l := range r.Languages {
			w("| %s | %s | %s | %s |\n", cell(l.Language), num(l.Files), num(l.Code), pct(l.Share))
		}
		w("\n")
		var lc []NamedCount
		for i, l := range r.Languages {
			if i == 8 {
				break
			}
			lc = append(lc, NamedCount{l.Language, l.Code})
		}
		w("%s", chartBlock("bars", "Lines of code by language", lc))
	}

	// 2. What the code does
	w("## 2. What the code does\n\n")
	if r.Overview != "" {
		if r.AI != nil && r.AI.Mode == "names and counts only" {
			w("*Written by AI (%s) from names and counts only, no code.*\n\n%s\n\n", r.AI.Model, r.Overview)
		} else {
			w("*Written by AI (%s) from per-file summaries.*\n\n%s\n\n", r.AI.Model, r.Overview)
		}
	} else {
		if r.AI != nil {
			w("The AI overview could not be written because the AI requests failed. See the notes at the end of this report, then run again.\n\n")
		} else {
			w("No AI overview (turn on AI summaries to generate one).\n\n")
		}
	}
	if len(r.Linked) > 0 {
		w("**Linked repositories (git submodules).** Each is its own repository with its own report.\n\n| Folder | Repository | Code here |\n|---|---|---|\n")
		for _, l := range r.Linked {
			in := "not checked out, not counted"
			if l.CheckedOut {
				in = "checked out, counted"
			}
			w("| %s | %s | %s |\n", cell(l.Path), cell(l.Repo), in)
		}
		w("\n")
	}
	if l := r.Origin.originLine(); l != "" {
		w("**Origin.** %s.\n\n", cell(l))
	}
	if g := r.Git; g != nil && g.agentLine() != "" {
		w("**AI coding assistance in the history.** %s. Only commit-message trailers are counted, never the message text.", cell(g.agentLine()))
		if g.AutomationCommits > 0 {
			w(" A further %d commits came from automation accounts (dependency and release bots), which are not counted as AI.", g.AutomationCommits)
		}
		w("\n\n")
	}
	if len(r.AgentFiles) > 0 {
		w("**AI coding-agent files present** (names only, not read): %s.\n\n", cell(strings.Join(r.AgentFiles, ", ")))
	}

	if len(r.Folders) > 0 {
		renderFolders(w, r)
	}

	// 3. Docs
	w("## 3. READMEs and docs\n\n")
	if len(r.Docs) == 0 {
		w("No documentation files found.\n\n")
	} else {
		shared := map[string]bool{}
		if r.SampleShare != nil {
			for _, p := range r.SampleShare.DocFiles {
				shared[p] = true
			}
		}
		if len(shared) > 0 {
			w("Documents marked yes in the last column are copied into the zip, in the sample folder, under the same path.\n\n| Document | Lines | Summary | In zip |\n|---|---:|---|---|\n")
		} else {
			w("| Document | Lines | Summary |\n|---|---:|---|\n")
		}
		for i, d := range r.Docs {
			if i == 100 {
				w("\n%d more documents not listed.\n", len(r.Docs)-100)
				break
			}
			if len(shared) > 0 {
				w("| %s | %s | %s | %s |\n", cell(d.Path), num(d.Lines), cell(d.Summary), map[bool]string{true: "yes", false: "no"}[shared[d.Path]])
			} else {
				w("| %s | %s | %s |\n", cell(d.Path), num(d.Lines), cell(d.Summary))
			}
		}
		w("\n")
	}

	// 4. Libraries
	w("## 4. Open-source libraries\n\n")
	if r.RepoLicense != "" {
		w("Repository licence: %s.\n\n", r.RepoLicense)
	}
	if len(r.Dependencies) == 0 {
		w("No dependency manifests found.\n\n")
	} else {
		eco := map[string]int{}
		for _, d := range r.Dependencies {
			eco[d.Ecosystem]++
		}
		var parts []string
		for _, e := range sortedKeysInt(eco) {
			parts = append(parts, fmt.Sprintf("%s: %d", e, eco[e]))
		}
		w("%d declared dependencies (%s). Licences of individual libraries are not yet checked.\n\n", len(r.Dependencies), strings.Join(parts, ", "))
		w("| Ecosystem | Library | Version | Used for | Manifest |\n|---|---|---|---|---|\n")
		for _, d := range r.Dependencies {
			use := "Runtime"
			if d.Dev {
				use = "Development / test"
			}
			w("| %s | %s | %s | %s | %s |\n", d.Ecosystem, cell(d.Name), cell(d.Version), use, cell(d.Manifest))
		}
		w("\n")
	}

	// 5. External services
	w("## 5. External APIs and services\n\n")
	if len(r.Services) == 0 {
		w("No known third-party services detected.\n\n")
	} else {
		w("| Service | Category | Found via | Files |\n|---|---|---|---:|\n")
		for _, s := range r.Services {
			w("| %s | %s | %s | %d |\n", s.Name, s.Category, strings.Join(s.FoundVia, ", "), s.Files)
		}
		w("\n")
	}
	if len(r.Hosts) > 0 {
		w("**Hostnames referenced in code and config** (%d):\n\n| Host | Files |\n|---|---:|\n", len(r.Hosts))
		for i, h := range r.Hosts {
			if i == 60 {
				w("\n%d more hosts in report.json.\n", len(r.Hosts)-60)
				break
			}
			w("| %s | %d |\n", cell(h.Host), h.Files)
		}
		w("\n")
	}
	if len(r.EnvVars) > 0 {
		w("**Environment variables the code reads** (names only, %d): %s\n\n", len(r.EnvVars), cell(strings.Join(r.EnvVars, ", ")))
	}

	// 6. Stack
	w("## 6. Frameworks, data stores and queues\n\n")
	if len(r.Stack) == 0 {
		w("None recognised.\n\n")
	} else {
		w("| Name | Category | Found via | Files |\n|---|---|---|---:|\n")
		for _, s := range r.Stack {
			w("| %s | %s | %s | %d |\n", s.Name, s.Category, strings.Join(s.FoundVia, ", "), s.Files)
		}
		w("\n")
	}

	// 7. Git
	w("## 7. Git history\n\n")
	if g := r.Git; g == nil {
		w("Not available.\n\n")
	} else {
		w("%s commits from %s to %s by %d contributors (%d active in the last 90 days). "+
			"Bus factor %d: that many people made half of all commits. %d branches, %d tags.\n\n",
			num(g.Commits), g.FirstCommit, g.LastCommit, g.Contributors, g.ActiveLast90Days, g.BusFactor, g.Branches, g.Tags)
		w("| Top contributor | Commits | Share |\n|---|---:|---:|\n")
		for _, c := range g.TopContributors {
			id := c.ID
			if c.Name != "" {
				id = c.Name
			}
			w("| %s | %s | %s |\n", cell(id), num(c.Commits), pct(c.Share))
		}
		w("\nContributors are shown as anonymous IDs unless --include-names was used.\n\n")
		var cc []NamedCount
		for _, c := range g.TopContributors {
			id := c.ID
			if c.Name != "" {
				id = c.Name
			}
			cc = append(cc, NamedCount{id, c.Commits})
		}
		w("%s", chartBlock("bars", "Commits by top contributors", cc))
		w("%s", chartBlock("columns", "Commits per month", monthSeries(g.CommitsPerMonth, 36)))
		years := map[string]int{}
		var ys []string
		for _, m := range g.CommitsPerMonth {
			if years[m.Month[:4]] == 0 {
				ys = append(ys, m.Month[:4])
			}
			years[m.Month[:4]] += m.Commits
		}
		w("| Year | Commits |\n|---|---:|\n")
		for _, y := range ys {
			w("| %s | %d |\n", y, years[y])
		}
		w("\n")
		if len(g.CommitList) > 0 {
			listed := len(g.CommitList)
			shown := listed
			if shown > 100 {
				shown = 100
			}
			w("**Commits on %s** (the %d most recent; all %s listed commits are in git-history.csv and report.json)\n\n", cell(orDash(g.MainBranch)), shown, num(listed))
			w("| Date | Commit | Author | Description | Files | Added | Removed |\n|---|---|---|---|---:|---:|---:|\n")
			for _, c := range g.CommitList[:shown] {
				d := c.Subject
				if d == "" {
					d = "-"
				}
				w("| %s | %s | %s | %s | %d | %d | %d |\n", c.Date, c.Hash, c.Author, cell(d), c.Files, c.Added, c.Deleted)
			}
			if g.CommitListTruncated {
				w("\nOnly the newest %s commits are listed.\n", num(listed))
			}
			w("\n")
		}
		if len(g.BranchList) > 0 {
			w("**Branches** (compared with %s)\n\n| Branch | Last commit | Last author | Commits ahead | Commits behind | Merged |\n|---|---|---|---:|---:|---|\n", cell(orDash(g.MainBranch)))
			lim := len(g.BranchList)
			if lim > 100 {
				lim = 100
			}
			for _, b := range g.BranchList[:lim] {
				m := "no"
				if b.Merged {
					m = "yes"
				}
				if b.Main {
					m = "main"
				}
				w("| %s | %s | %s | %d | %d | %s |\n", cell(b.Name), b.LastCommit, b.Author, b.Ahead, b.Behind, m)
			}
			if len(g.BranchList) > lim {
				w("\nThe other %d branches are in report.json.\n", len(g.BranchList)-lim)
			}
			w("\n")
		}
		if len(g.TagList) > 0 {
			w("**Tags**: ")
			lim := len(g.TagList)
			if lim > 20 {
				lim = 20
			}
			var ts []string
			for _, t := range g.TagList[:lim] {
				ts = append(ts, t.Name+" ("+t.Date+")")
			}
			w("%s", cell(strings.Join(ts, ", ")))
			if len(g.TagList) > lim {
				w(" and %d more in report.json", len(g.TagList)-lim)
			}
			w("\n\n")
		}
	}

	if p := r.PRs; p != nil {
		w("**Pull requests** (read from GitHub for %s; counts only)\n\n", cell(p.Repo))
		w("| Measure | Result |\n|---|---|\n")
		w("| Opened | %s |\n| Merged | %s |\n| Closed without merging | %s |\n| Still open | %s |\n", num(p.Opened), num(p.Merged), num(p.ClosedUnmerged), num(p.Open))
		w("| Reviewed by someone other than the author | %s |\n| Merged after such a review | %s |\n", num(p.Reviewed), num(p.MergedReviewed))
		if p.Merged > 0 {
			w("| Median time to merge | %.1f hours |\n", p.MedianHoursToMerge)
		}
		if p.Closed > 0 {
			w("| Average comments per closed pull request | %.1f |\n| Average reviews per closed pull request | %.1f |\n", p.AvgCommentsClosed, p.AvgReviewsClosed)
		}
		w("\n")
		if p.Truncated {
			w("Only the first 30,000 pull requests were counted.\n\n")
		}
		w("%s", chartBlock("columns", "Pull requests opened per month", monthSeries(p.PerMonth, 36)))
		if is := p.Issues; is != nil {
			w("**Issues** (read from GitHub; counts only)\n\n| Measure | Result |\n|---|---|\n")
			w("| Opened | %s |\n| Closed | %s |\n| Still open | %s |\n", num(is.Opened), num(is.Closed), num(is.Open))
			if is.Closed > 0 {
				w("| Median time to close | %.1f hours |\n| Average comments per closed issue | %.1f |\n", is.MedianHoursToClose, is.AvgCommentsClosed)
			}
			w("\n")
			if is.Opened > 0 {
				w("%s", chartBlock("columns", "Issues opened per month", monthSeries(is.PerMonth, 36)))
			}
		} else if p.IssuesNote != "" {
			w("%s\n\n", cell(p.IssuesNote))
		}
	}

	// 8. Analytics
	if a := r.Analytics; a != nil {
		w("## 8. Analytics\n\n")
		w("| Measure | Result |\n|---|---|\n")
		w("| Source size | about %s tokens (estimate) |\n", num(a.SourceTokens))
		if a.HistoryTokens > 0 {
			w("| Git history size | about %s tokens (estimate) |\n", num(a.HistoryTokens))
		}
		w("| Average / median source file | %d / %d lines |\n", a.AvgFileLines, a.MedianFileLines)
		w("| Comments per line of code | %.2f |\n", a.CommentRatio)
		w("| Dependencies | %d runtime, %d development |\n", a.RuntimeDeps, a.DevDeps)
		if r.Git != nil {
			w("| History span | %.1f years, %d active months |\n", a.AgeYears, a.ActiveMonths)
			w("| Commits last 12 months / the 12 before | %s / %s |\n", num(a.Last12Months), num(a.Previous12Months))
			w("| Average commits in an active month | %.1f |\n", a.AvgCommitsPerMonth)
			if a.Trend != "" {
				w("| Recent trend | %s |\n", cell(a.Trend))
			}
			if a.Status != "" {
				w("| Maintenance status | %s |\n", cell(a.Status))
			}
		}
		w("| Git history | %s |\n| CI on pull requests | %s |\n", a.HistoryComplete, a.CIOnPRs)
		if a.CoveragePct != nil {
			w("| Test coverage | %.1f%% (read from %s) |\n", *a.CoveragePct, cell(a.CoverageSource))
		} else {
			w("| Test coverage | Not measured (no coverage report found in the project) |\n")
		}
		w("\n%s\n\n", a.TokenNote)
		w("%s", chartBlock("bars", "Where the code lives (lines of code by top-level folder)", a.TopFolders))
		w("%s", chartBlock("columns", "Source files by size", a.FileSizes))
		w("%s", chartBlock("bars", "Largest source files (lines)", a.LargestFiles))
		w("%s", chartBlock("bars", "Most frequently changed files (commits touching them)", a.Hotspots))
	}

	// 9. Buyer token check
	if bq := r.Qualification; bq != nil {
		w("## 9. Token count and buyer check\n\n")
		w("%s\n\n", bq.Verdict)
		w("| Measure | Result |\n|---|---|\n")
		w("| Counted tokens (after exclusions) | %s |\n", num(bq.CountedTokens))
		w("| In languages the buyer pays for | %s (%.1f%%) |\n", num(bq.BoughtTokens), bq.SharePct)
		w("| In other languages | %s |\n", num(bq.OtherTokens))
		w("| Indicative payout at the buyer's rates | $%s (before the lab's own cleaning and deduplication) |\n\n", num(int(math.Round(bq.IndicativeUSD))))
		if len(bq.Bought) > 0 {
			w("| Language the buyer pays for | Files | Tokens | Rate per million | Indicative USD |\n|---|---:|---:|---:|---:|\n")
			for _, b := range bq.Bought {
				w("| %s | %s | %s | $%.0f | $%s |\n", cell(b.Language), num(b.Files), num(b.Tokens), b.RateUSD, num(int(math.Round(b.PayUSD))))
			}
			w("\n")
		}
		if len(bq.Other) > 0 {
			w("| Other language (counted, not paid for) | Files | Tokens |\n|---|---:|---:|\n")
			for i, o := range bq.Other {
				if i == 10 {
					break
				}
				w("| %s | %s | %s |\n", cell(o.Language), num(o.Files), num(o.Tokens))
			}
			w("\n")
		}
		var tc []NamedCount
		for _, b := range bq.Bought {
			tc = append(tc, NamedCount{b.Language + " (paid)", b.Tokens})
		}
		for i, o := range bq.Other {
			if i == 5 {
				break
			}
			tc = append(tc, NamedCount{o.Language, o.Tokens})
		}
		w("%s", chartBlock("bars", "Counted tokens by language", tc))
		w("%s", chartBlock("bars", "Tokens left out of the count, by reason", bq.Excluded))
		w("| Buyer rule | Result | Basis |\n|---|---|---|\n")
		for _, c := range bq.Checks {
			w("| %s | %s | %s |\n", cell(c.Name), cell(c.Result), cell(c.Basis))
		}
		w("\n%s\n\n", bq.Tokenizer)
		w("How this is counted: tests, headers and build files count (build files with the main language). Generated and vendored code, minified files, docs, data, config and lockfiles are left out. " +
			"HTML and CSS stay in the count as other languages, which is the cautious reading of the 85%% rule. " +
			"C files under folders named firmware, embedded, mcu, bsp, rtos, stm32 and similar are priced as embedded C: that is a path-based guess the seller should confirm.\n\n")
	}
	if fs := r.FileSample; fs != nil {
		w("### Representative file sample (about 10%%)\n\nA mini version of the codebase: %d of %s counted files (%.1f%%), holding %.1f%% of the counted tokens. "+
			"%s %s Full list: file-sample.csv.\n\n",
			fs.Picked, num(fs.Eligible), fs.FilePct, fs.TokenPct, sampleSentence(r), fs.Method)
		w("| Language | Counted files | In sample | Share of files | Share of sample |\n|---|---:|---:|---:|---:|\n")
		for i, l := range fs.ByLanguage {
			if i == 12 {
				break
			}
			w("| %s | %s | %s | %.1f%% | %.1f%% |\n", cell(l.Language), num(l.Files), num(l.SampleFiles), 100*float64(l.Files)/float64(fs.Eligible), 100*float64(l.SampleFiles)/float64(fs.Picked))
		}
		w("\n| Sample file | Language | Lines | Tokens | Why |\n|---|---|---:|---:|---|\n")
		for i, f := range fs.Files {
			if i == 40 {
				w("| ... %s more in file-sample.csv | | | | |\n", num(len(fs.Files)-40))
				break
			}
			w("| %s | %s | %s | %s | %s |\n", cell(f.Path), cell(f.Language), num(f.Lines), num(f.Tokens), f.Why)
		}
		w("\n")
	}

	// 10. Quality
	q := r.Quality
	w("## 10. Quality signals\n\n| Signal | Result |\n|---|---|\n")
	w("| Test files | %s (%s lines; %.2f test lines per line of other code) |\n", num(q.TestFiles), num(q.TestCodeLines), q.TestToCode)
	w("| CI | %s |\n", orNone(q.CI))
	w("| Linters and formatters | %s |\n", orNone(q.Linters))
	w("| Infrastructure | %s |\n", orNone(q.Infrastructure))
	w("| README / Licence / Contributing / Security policy / Changelog | %s / %s / %s / %s / %s |\n\n",
		yesNo(q.HasReadme), yesNo(q.HasLicense), yesNo(q.HasContributing), yesNo(q.HasSecurity), yesNo(q.HasChangelog))

	// 9. Secrets
	w("## 11. Secrets check\n\n")
	if r.Secrets.Total == 0 {
		w("No likely hard-coded secrets found.\n\n")
	} else {
		w("%d possible hard-coded secrets in %d files. Values are never included.\n\n| Type | Count |\n|---|---:|\n", r.Secrets.Total, r.Secrets.Files)
		for _, k := range sortedKeysInt(r.Secrets.ByType) {
			w("| %s | %d |\n", k, r.Secrets.ByType[k])
		}
		w("\n")
	}

	// 11. Inventory row
	if r.Inventory != nil {
		w("## 12. Inventory row\n\nThe same facts laid out as one row of the buyer's codebase inventory (also saved as inventory-row.csv). " +
			"Pull request fields are filled only when GitHub was asked for them; blank fields are ones this tool cannot measure from a folder.\n\n| Field | Value |\n|---|---|\n")
		for i, h := range inventoryHeaders {
			v := r.Inventory.values()[i]
			if v == "" {
				v = "-"
			}
			w("| %s | %s |\n", h, cell(v))
		}
		w("\n")
	}

	// 12. Inventory
	w("## 13. File inventory\n\n| File | Language | Lines | Purpose |\n|---|---|---:|---|\n")
	for _, f := range r.Files {
		if f.Kind == kindData || f.Kind == kindOther {
			continue
		}
		w("| %s | %s | %s | %s |\n", cell(f.Path), cell(f.Language), num(f.Lines), cell(f.Purpose))
	}
	w("\nData files, lockfiles and unrecognised files are counted above but not listed; see report.json.\n\n")

	// About
	w("## About this report\n\n")
	w("- Leak check: %s\n", r.LeakCheck)
	if r.AI != nil && r.AI.Requests == 0 && r.AI.Provider == "the seller's coding agent" {
		if r.SampleShare != nil {
			w("- AI: description written by the seller's own coding agent from names and counts; the agent also opened the candidate files to choose the sample. No other AI request was made.\n")
		} else {
			w("- AI: description written by the seller's own coding agent from names and counts only. No other AI request was made.\n")
		}
	} else if r.AI != nil {
		w("- AI: %s, model %s. %d files and %d docs were sent; %d requests, %d from cache, %d failed; %s input and %s output tokens.\n",
			r.AI.Provider, r.AI.Model, r.AI.FilesSent, r.AI.DocsSent, r.AI.Requests, r.AI.CachedResults, r.AI.Failed,
			num(r.AI.InputTokens), num(r.AI.OutputTokens))
	} else {
		w("- AI: not used. No network calls were made.\n")
	}
	for _, n := range r.Notes {
		w("- %s\n", n)
	}
	return b.String()
}

func orNone(s []string) string {
	if len(s) == 0 {
		return "None found"
	}
	return cell(strings.Join(s, ", "))
}

func sortedKeysInt(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// isRealDoc leaves out test fixtures and stray text files.
func isRealDoc(p string) bool {
	l := strings.ToLower(p)
	if strings.Contains(l, "testdata/") || strings.Contains(l, "fixtures/") || strings.Contains(l, "node_modules/") {
		return false
	}
	if strings.HasSuffix(l, ".txt") {
		b := path.Base(l)
		return !strings.Contains(l, "/") || strings.HasPrefix(b, "readme") || strings.HasPrefix(b, "changelog") || strings.HasPrefix(l, "docs/")
	}
	return true
}

// monthSeries fills gaps so a chart shows quiet months too, newest n months at most.
func monthSeries(ms []MonthCount, n int) []NamedCount {
	if len(ms) == 0 {
		return nil
	}
	have := map[string]int{}
	for _, m := range ms {
		have[m.Month] = m.Commits
	}
	end, err := time.Parse("2006-01", ms[len(ms)-1].Month)
	if err != nil {
		return nil
	}
	start, _ := time.Parse("2006-01", ms[0].Month)
	var out []NamedCount
	for t := end; !t.Before(start) && len(out) < n; t = t.AddDate(0, -1, 0) {
		k := t.Format("2006-01")
		out = append([]NamedCount{{k, have[k]}}, out...)
	}
	return out
}

// writeFileAtomic writes to a temporary file and renames it into place, so a
// download that happens while the report is being rewritten (the AI pass runs
// after the first report is shown) never sees a half-written or locked file.
func writeFileAtomic(p string, data []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	var err error
	for i := 0; i < 20; i++ { // Windows refuses to replace a file that is open for reading; wait a moment
		if err = os.Rename(tmp, p); err == nil {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	os.Remove(tmp)
	return err
}

// readFileRetry reads a report file, waiting briefly if Windows reports it busy
// because it is being swapped in (see writeFileAtomic).
func readFileRetry(p string) ([]byte, error) {
	var data []byte
	var err error
	for i := 0; i < 80; i++ {
		if data, err = os.ReadFile(p); err == nil {
			return data, nil
		}
		if os.IsNotExist(err) && i > 10 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	return data, err
}
