package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// InventoryRow is one row of the buyer's codebase inventory sheet. Fields the
// tool cannot measure from the folder are left blank, never guessed.
type InventoryRow struct {
	Title        string `json:"title"`
	Description  string `json:"description"`
	Scope        string `json:"scope"`
	RepoCount    string `json:"repo_count"`
	DomainTags   string `json:"domain_tags"`
	OtherDomain  string `json:"other_domain"`
	Exclusivity  string `json:"exclusivity"`
	PriceUSD     string `json:"price_usd"`
	HistoryStart string `json:"history_start"`
	HistoryEnd   string `json:"history_end"`
	LinesOfCode  string `json:"lines_of_code"`
	LoCBasis     string `json:"loc_basis"`
	Commits      string `json:"commits"`
	PullRequests string `json:"pull_requests"`
	MergedPRs    string `json:"merged_prs"`
	ReviewedPRs  string `json:"reviewed_prs"`
	Contributors string `json:"contributors"`
	SourceFiles  string `json:"source_files"`
	TestFiles    string `json:"test_files"`
	Languages    string `json:"primary_languages"`
	Coverage     string `json:"test_coverage_pct"`
	CIOnPRs      string `json:"ci_on_prs"`
	PrivateData  string `json:"private_data"`
	SourceTokens string `json:"source_tokens"`
	HistTokens   string `json:"git_history_tokens"`
	HistComplete string `json:"git_history_completeness"`
	TechStack    string `json:"tech_stack"`
	Notes        string `json:"notes"`
	TokensByLang string `json:"tokens_by_language"`
	Tokenizer    string `json:"tokenizer"`
	BoughtShare  string `json:"share_in_bought_languages_pct"`
	PayoutUSD    string `json:"indicative_payout_usd"`
	CompanyType  string `json:"origin_company_type"`
	Industry     string `json:"origin_industry"`
	Region       string `json:"origin_region"`
	RightsBasis  string `json:"rights_basis"`
	Visibility   string `json:"github_visibility"`
	ForkOf       string `json:"fork_of"`
	Archived     string `json:"archived"`
	Licence      string `json:"github_licence"`
	AIShare      string `json:"ai_assisted_commits_pct"`
	AITools      string `json:"ai_tools_seen"`
}

var inventoryHeaders = []string{"Codebase name", "Description", "Scope", "Repositories", "Domain tags", "Other domain", "Exclusivity",
	"Price (USD)", "History start", "History end", "Lines of code", "LoC basis", "Commits", "Pull requests", "Merged PRs",
	"Reviewed PRs", "Contributors", "Source files", "Test files", "Primary languages", "Test coverage (%)", "CI on PRs",
	"Private data", "Source tokens", "Git history tokens", "Git history completeness", "Tech stack", "Notes",
	"Tokens by language", "Tokenizer", "Share in bought languages (%)", "Indicative payout (USD)",
	"Origin: company type", "Origin: industry", "Origin: region", "Rights basis",
	"GitHub visibility", "Fork of (public project)", "Archived", "GitHub licence", "AI-assisted commits (%)", "AI tools seen in history"}

func (i InventoryRow) values() []string {
	return []string{i.Title, i.Description, i.Scope, i.RepoCount, i.DomainTags, i.OtherDomain, i.Exclusivity, i.PriceUSD,
		i.HistoryStart, i.HistoryEnd, i.LinesOfCode, i.LoCBasis, i.Commits, i.PullRequests, i.MergedPRs, i.ReviewedPRs,
		i.Contributors, i.SourceFiles, i.TestFiles, i.Languages, i.Coverage, i.CIOnPRs, i.PrivateData, i.SourceTokens,
		i.HistTokens, i.HistComplete, i.TechStack, i.Notes, i.TokensByLang, i.Tokenizer, i.BoughtShare, i.PayoutUSD,
		i.CompanyType, i.Industry, i.Region, i.RightsBasis,
		i.Visibility, i.ForkOf, i.Archived, i.Licence, i.AIShare, i.AITools}
}

func itoa(n int) string { return strconv.Itoa(n) }

// BuildInventory fills the row from the report and the seller's own inputs.
func BuildInventory(r *Report, in Inputs) InventoryRow {
	a := r.Analytics
	row := InventoryRow{Title: r.Repository, Description: in.Description, Scope: in.Scope, DomainTags: in.DomainTags,
		Exclusivity: in.Exclusivity, PriceUSD: in.Price, Notes: in.Notes,
		CompanyType: in.CompanyType, Industry: in.Industry, Region: in.Region, RightsBasis: in.RightsBasis}
	if row.Scope == "" {
		row.Scope = "single repository"
	}
	n := in.RepoCount
	if n <= 0 {
		n = 1
	}
	row.RepoCount = itoa(n)
	if row.DomainTags == "" {
		row.DomainTags = r.AIDomainTags
	}
	if row.Description == "" {
		row.Description = overviewPurpose(r.Overview)
	}
	srcCode, srcFiles := sourceFigures(r)
	row.LinesOfCode, row.SourceFiles = itoa(srcCode), itoa(srcFiles)
	row.LoCBasis = "Code lines (no blanks or comments) in source, markup and config files, counted by codebase-report v" + version + ". Docs, data files and lockfiles are excluded."
	row.TestFiles = itoa(r.Quality.TestFiles)
	var langs []string
	for i, l := range r.Languages {
		if i == 4 {
			break
		}
		langs = append(langs, l.Language)
	}
	row.Languages = strings.Join(langs, "; ")
	var stack []string
	for i, l := range r.Languages {
		if i == 3 {
			break
		}
		stack = append(stack, l.Language)
	}
	seen := map[string]bool{}
	for _, f := range append(append([]Finding{}, r.Stack...), r.Services...) {
		if !seen[f.Name] {
			seen[f.Name] = true
			stack = append(stack, f.Name)
		}
	}
	row.TechStack = strings.Join(stack, "; ")
	if g := r.Git; g != nil {
		row.HistoryStart, row.HistoryEnd = g.FirstCommit, g.LastCommit
		row.Commits, row.Contributors = itoa(g.Commits), itoa(g.Contributors)
	}
	if m := r.Origin; m != nil {
		row.Visibility, row.ForkOf, row.Licence = m.Visibility, m.ForkOf, m.License
		if m.Fork && m.ForkOf == "" {
			row.ForkOf = "fork of a non-public repository"
		}
		row.Archived = "no"
		if m.Archived {
			row.Archived = "yes"
		}
	}
	if g := r.Git; g != nil && g.Commits > 0 {
		row.AIShare = trimFloat(g.agentShare())
		var tools []string
		for _, t := range g.AgentTools {
			tools = append(tools, t.Name+" ("+itoa(t.Count)+")")
		}
		row.AITools = strings.Join(tools, "; ")
	}
	if a != nil {
		row.SourceTokens = itoa(a.SourceTokens)
		if a.HistoryTokens > 0 {
			row.HistTokens = itoa(a.HistoryTokens)
		}
		row.HistComplete, row.CIOnPRs = a.HistoryComplete, a.CIOnPRs
		if a.CoveragePct != nil {
			row.Coverage = strconv.FormatFloat(*a.CoveragePct, 'f', 2, 64)
		}
	}
	if bq := r.Qualification; bq != nil {
		row.SourceTokens = itoa(bq.CountedTokens)
		row.TokensByLang = bq.byLanguageText()
		row.Tokenizer = "estimate (about 4 bytes per token); not tiktoken o200k_base"
		if bq.Exact {
			row.Tokenizer = "tiktoken o200k_base (bundled)"
		}
		row.BoughtShare = strconv.FormatFloat(bq.SharePct, 'f', 1, 64)
		row.PayoutUSD = itoa(int(math.Round(bq.IndicativeUSD)))
	}
	if p := r.PRs; p != nil {
		row.PullRequests, row.MergedPRs, row.ReviewedPRs = itoa(p.Opened), itoa(p.Merged), itoa(p.Reviewed)
	}
	if r.Secrets.Total == 0 {
		row.PrivateData = "No hard-coded secrets found by this tool's scan. Customer data was not checked for."
	} else {
		row.PrivateData = fmt.Sprintf("%d possible hard-coded secrets flagged (values not included). Seller to confirm they are removed.", r.Secrets.Total)
	}
	return row
}

// overviewPurpose returns the first bullet under "Purpose" in the AI overview.
func overviewPurpose(ov string) string {
	lines := strings.Split(ov, "\n")
	for i, l := range lines {
		if strings.Contains(strings.ToLower(l), "purpose") && strings.HasPrefix(strings.TrimSpace(l), "#") {
			for _, n := range lines[i+1:] {
				n = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(n), "- "))
				if n != "" && !strings.HasPrefix(n, "#") {
					return n
				}
			}
		}
	}
	return ""
}

func inventoryCSV(row InventoryRow) []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write(inventoryHeaders)
	w.Write(row.values())
	w.Flush()
	return b.Bytes()
}
