package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Terminal flow for coding agents. The page and the plain `scan` command are not
// touched. Steps: repos (list names) -> about (the seller's four facts) ->
// scan --agent (report + a names-and-counts brief) -> the agent writes ai-answer.txt ->
// finish (adds the descriptions, checks for leaks, rebuilds the PDF, Excel and zip).

const runFile = "run.json"

// exitFunc is os.Exit; tests replace it.
var exitFunc = os.Exit

// runConfig is what finish needs to repeat the scan. It stays on the seller's computer
// (it holds the code folder's path) and is never put in a zip.
type runConfig struct {
	Path             string   `json:"path"`
	Out              string   `json:"out"`
	Multi            bool     `json:"multi"`
	Repos            []string `json:"repos"`
	Names            []string `json:"names"`
	Inputs           Inputs   `json:"inputs"`
	Salt             string   `json:"salt"`
	IncludeNames     bool     `json:"include_names"`
	NoCommitMessages bool     `json:"no_commit_messages"`
	MaxFileSize      int64    `json:"max_file_size"`
	Concurrency      int      `json:"concurrency"`
}

const aboutTemplate = `# Fill in the four lines below, then save this file. All four are required.
# These are your own statements about the code, so type them yourself.
company_type: 
industry: 
region: 
rights_basis: 
# Optional. Say yes to let your coding agent read a short, cleaned excerpt of your READMEs
# (no code, no web addresses, no emails) so the description is more accurate. Default: no.
share_readme_text: no
# Say yes to include about 10% of your files (their contents, capped at 300 files per
# repository) in the zip, with the full folder structure, so a buyer can see a
# representative sample. Files that may hold secrets and .env files are never included.
# Your coding agent will open those sample files to choose them. Default: no.
share_sample_files: yes
`

// readAbout loads about.txt into inputs and returns the names of fields still empty.
func readAbout(path string, in *Inputs) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	vals := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.Index(line, ":"); i > 0 {
			k := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(line[:i]), "-", "_"))
			vals[k] = strings.TrimSpace(line[i+1:])
		}
	}
	set := func(dst *string, key string) {
		if v := vals[key]; v != "" && *dst == "" {
			*dst = v
		}
	}
	set(&in.CompanyType, "company_type")
	set(&in.Industry, "industry")
	set(&in.Region, "region")
	set(&in.RightsBasis, "rights_basis")
	switch strings.ToLower(vals["share_readme_text"]) {
	case "yes", "y", "true":
		in.ShareDocs = true
	}
	switch strings.ToLower(vals["share_sample_files"]) {
	case "yes", "y", "true":
		in.ShareSample = true
	}
	var missing []string
	for _, f := range []struct{ name, v string }{{"company_type", in.CompanyType}, {"industry", in.Industry}, {"region", in.Region}, {"rights_basis", in.RightsBasis}} {
		if strings.TrimSpace(f.v) == "" {
			missing = append(missing, f.name)
		}
	}
	return missing, nil
}

func filterRepos(repos, only []string) []string {
	if len(only) == 0 {
		return repos
	}
	want := map[string]bool{}
	for _, n := range only {
		want[strings.ToLower(strings.TrimSpace(n))] = true
	}
	var out []string
	for _, r := range repos {
		if want[strings.ToLower(filepath.Base(r))] {
			out = append(out, r)
		}
	}
	return out
}

func die(code int, format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	exitFunc(code)
}

// cmdRepos lists the repository names under a folder. Names only.
func cmdRepos(args []string) {
	if len(args) != 1 {
		die(2, "usage: codebase-report repos <folder>")
	}
	abs, err := filepath.Abs(args[0])
	if err != nil || !isDir(abs) {
		die(2, "error: %s is not a folder", args[0])
	}
	repos := findRepos(abs)
	if len(repos) == 0 {
		fmt.Println("No git repositories found. The folder would be reported as one project, with no git history and no GitHub counts.")
		return
	}
	if len(repos) == 1 && repos[0] == abs {
		fmt.Printf("This folder is one repository: %s (%s)\n", filepath.Base(abs), ghLabel(abs))
		return
	}
	fmt.Printf("Found %d repositories:\n", len(repos))
	for _, r := range repos {
		fmt.Printf("  %s (%s)\n", filepath.Base(r), ghLabel(r))
	}
	fmt.Println("To report only some of them, add: --only name1,name2")
}

func ghLabel(dir string) string {
	if repo := detectGitHubRepo(dir); repo != "" {
		return "git, GitHub: " + repo
	}
	return "git, no GitHub remote"
}

// cmdAbout writes about.txt for the seller to fill in.
func cmdAbout(args []string) {
	fs := flag.NewFlagSet("about", flag.ExitOnError)
	file := fs.String("file", "about.txt", "")
	var in Inputs
	fs.StringVar(&in.CompanyType, "company-type", "", "")
	fs.StringVar(&in.Industry, "industry", "", "")
	fs.StringVar(&in.Region, "region", "", "")
	fs.StringVar(&in.RightsBasis, "rights", "", "")
	fs.Parse(args)
	abs, _ := filepath.Abs(*file)
	if in.CompanyType != "" || in.Industry != "" || in.Region != "" || in.RightsBasis != "" {
		// The person's own words, passed through as typed. All four are needed.
		clean := func(s string) string { return strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(s)) }
		body := fmt.Sprintf("company_type: %s\nindustry: %s\nregion: %s\nrights_basis: %s\n", clean(in.CompanyType), clean(in.Industry), clean(in.Region), clean(in.RightsBasis))
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			die(1, "error: %v", err)
		}
		var tmp Inputs
		if missing, _ := readAbout(abs, &tmp); len(missing) > 0 {
			die(2, "error: still missing: %s. Ask the person for these, in their own words.", strings.Join(missing, ", "))
		}
		fmt.Println("Saved", abs)
		return
	}
	if _, err := os.Stat(abs); err == nil {
		fmt.Println("about.txt already exists:", abs)
		fmt.Println("Ask the person to check that all four lines are filled in.")
		return
	}
	if err := os.WriteFile(abs, []byte(aboutTemplate), 0o644); err != nil {
		die(1, "error: %v", err)
	}
	fmt.Println("Created", abs)
	fmt.Println("NEXT: ask the person to open it, type their answers on the four lines, and save it. Do not fill it in for them.")
}

// runAgentScan is `scan --agent`: the report for a coding agent to drive.
func runAgentScan(o options, only []string, aboutFile string) {
	abs, err := filepath.Abs(o.root)
	if err != nil || !isDir(abs) {
		die(2, "error: %s is not a folder", o.root)
	}
	if aboutFile == "" {
		die(2, "error: --agent needs --about about.txt. Run `codebase-report about` first and have the person fill it in.")
	}
	missing, err := readAbout(aboutFile, &o.inputs)
	if err != nil {
		die(2, "error: cannot read %s: %v. Run `codebase-report about` first.", aboutFile, err)
	}
	if len(missing) > 0 {
		die(2, "error: these lines in %s are still empty: %s. Ask the person to fill them in and save the file.", aboutFile, strings.Join(missing, ", "))
	}
	if o.out, err = filepath.Abs(o.out); err != nil {
		die(1, "error: %v", err)
	}
	o.root, o.github, o.noAI, o.yes, o.agentPrompt = abs, true, true, true, true
	os.Remove(filepath.Join(o.out, agentAnswerFile)) // never reuse an old answer

	repos := findRepos(abs)
	multi := !(len(repos) == 1 && repos[0] == abs) && len(repos) > 0
	if multi {
		if repos = filterRepos(repos, only); len(repos) == 0 {
			die(2, "error: none of the --only names match a repository. Run `codebase-report repos` to see the names.")
		}
	} else {
		repos = []string{abs}
	}
	// GitHub counts are required: stop early, before the long scan, if no login is available.
	need := ""
	for _, r := range repos {
		if isGitDir(r) && detectGitHubRepo(r) != "" {
			need = filepath.Base(r)
			break
		}
	}
	if need != "" && githubToken("") == "" {
		die(3, "GITHUB LOGIN NEEDED: GitHub counts are required and no login was found (for example for %s).\nAsk the person to run `gh auth login` in their own terminal (or set GITHUB_TOKEN), then run this command again. Never ask them to paste a token to you.", need)
	}

	var names []string
	var items []agentItem
	failed := []string{}
	status := map[string]string{}
	if multi {
		logf("Found %d repositories under %s", len(repos), abs)
		res, err := runMany(o, repos)
		if err != nil {
			die(1, "error: %v", err)
		}
		for _, r := range res {
			if r.Error != "" {
				die(1, "error: %s could not be reported: %s", r.Name, r.Error)
			}
			names = append(names, r.Name)
			items = append(items, agentItem{r.Name, r.agentPrompt})
			status[r.Name] = r.ghStatus
		}
	} else {
		rep, err := runReport(o)
		if err != nil {
			die(1, "error: %v", err)
		}
		n := filepath.Base(abs)
		names = []string{n}
		items = []agentItem{{n, rep.agentPrompt}}
		status[n] = rep.ghStatus
	}
	for _, n := range names {
		if strings.HasPrefix(status[n], "FAILED") {
			failed = append(failed, n+": "+strings.TrimPrefix(status[n], "FAILED: "))
		}
	}
	rc := runConfig{Path: abs, Out: o.out, Multi: multi, Repos: repos, Names: names, Inputs: o.inputs, Salt: o.salt,
		IncludeNames: o.includeNames, NoCommitMessages: o.noCommitMessages, MaxFileSize: o.maxFileSize, Concurrency: o.concurrency}
	js, _ := json.MarshalIndent(rc, "", "  ")
	if err := writeFileAtomic(filepath.Join(o.out, runFile), js); err != nil {
		die(1, "error: %v", err)
	}
	if err := writeFileAtomic(filepath.Join(o.out, agentPromptFile), []byte(agentPromptText(o.out, items))); err != nil {
		die(1, "error: %v", err)
	}

	fmt.Println()
	fmt.Println("REPORT MADE for", len(names), "repositories. Not ready to upload yet.")
	sort.Strings(names)
	for _, n := range names {
		fmt.Printf("  %s: GitHub counts %s\n", n, orDash(status[n]))
	}
	if len(failed) > 0 {
		fmt.Println("GITHUB COUNTS FAILED for:", strings.Join(failed, "; "))
		fmt.Println("Tell the person. They may need to run `gh auth login`, or may not have access to that repository. Then run the same scan command again.")
	}
	fmt.Println()
	fmt.Println("NEXT: read ONLY", filepath.Join(o.out, agentPromptFile))
	fmt.Println("      write your answers to", filepath.Join(o.out, agentAnswerFile))
	fmt.Println("      then run: codebase-report finish --out", `"`+o.out+`"`)
	if len(failed) > 0 {
		exitFunc(3)
	}
}

// runFinish is `finish`: adds the agent's descriptions and rebuilds everything.
func runFinish(args []string) {
	fs := flag.NewFlagSet("finish", flag.ExitOnError)
	out := fs.String("out", "codebase-report-out", "")
	checkOnly := fs.Bool("check-only", false, "only list the warnings about the answers (copied README text, wrong figures, hedging); writes nothing and skips the slow leak check")
	fs.Parse(args)
	dir, _ := filepath.Abs(*out)
	data, err := os.ReadFile(filepath.Join(dir, runFile))
	if err != nil {
		die(2, "error: %s has no %s. Run `codebase-report scan --agent` first.", dir, runFile)
	}
	var rc runConfig
	if err := json.Unmarshal(data, &rc); err != nil {
		die(2, "error: %s is damaged: %v", filepath.Join(dir, runFile), err)
	}
	ansPath := filepath.Join(dir, agentAnswerFile)
	text, err := os.ReadFile(ansPath)
	if err != nil {
		die(2, "error: the answers are not there yet. Write them to %s (see %s), then run this again.", ansPath, filepath.Join(dir, agentPromptFile))
	}
	answers := parseAgentAnswers(string(text), rc.Names)
	var missing []string
	for _, n := range rc.Names {
		if answers[n] == "" {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		die(2, "error: no usable answer for: %s.\nEach answer must start with its header line (%s name) and then have DESCRIPTION:, DOMAIN: and COMPONENTS: lines, exactly as %s asks. Fix %s and run this again.",
			strings.Join(missing, ", "), repoMarker, agentPromptFile, ansPath)
	}
	if *checkOnly {
		checkAnswersOnly(dir, rc, answers)
		return
	}
	// A repository with a saved scan needs no GitHub call; one without is scanned again.
	var scanAgain []string
	if rc.Multi {
		for i, n := range repoOutNames(rc.Repos) {
			if loadScanState(filepath.Join(dir, n), rc.Repos[i]) == nil {
				scanAgain = append(scanAgain, rc.Repos[i])
			}
		}
	} else if loadScanState(dir, rc.Path) == nil {
		scanAgain = []string{rc.Path}
	}
	if need := githubToken(""); need == "" {
		for _, r := range scanAgain {
			if isGitDir(r) && detectGitHubRepo(r) != "" {
				die(3, "GITHUB LOGIN NEEDED: no GitHub login was found. Ask the person to run `gh auth login` in their own terminal, then run this again.")
			}
		}
	}
	o := options{root: rc.Path, out: rc.Out, inputs: rc.Inputs, salt: rc.Salt, includeNames: rc.IncludeNames, noCommitMessages: rc.NoCommitMessages,
		maxFileSize: rc.MaxFileSize, concurrency: rc.Concurrency, github: true, noAI: true, yes: true, agentPrompt: true, fromState: true}
	if o.maxFileSize == 0 {
		o.maxFileSize = 1 << 20
	}
	if o.concurrency == 0 {
		o.concurrency = 4
	}
	if rc.Multi {
		o.agentAnswers = answers
		if _, err := runMany(o, rc.Repos); err != nil {
			die(1, "error: %v", err)
		}
	} else {
		o.agentAnswer = answers[rc.Names[0]]
		if _, err := runReport(o); err != nil {
			die(1, "error: %v", err)
		}
	}
	zip := filepath.Join(dir, zipFileName(rc.Path))
	fmt.Println()
	fmt.Printf("DONE. Descriptions added to %d repositories, leak check passed, PDF, Excel and zip rebuilt.\n", len(rc.Names))
	fmt.Println("ZIP:", zip)
	fmt.Println("NEXT: tell the person the zip path above and ask them to upload it in the form:", defaultUploadURL)
	fmt.Println("      Do not upload it yourself.")
}
