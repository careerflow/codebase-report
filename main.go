// codebase-report scans a local repository and writes a report that describes
// the codebase without including any of its source code.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const version = "0.7.11"

// defaultUploadURL is the form where sellers upload the finished zip. The page links to
// it. Override when building: go build -ldflags "-X main.defaultUploadURL=https://...".
var defaultUploadURL = "https://forms.gle/2joMcpBhyKBZxfG48"

type options struct {
	root             string
	out              string
	llm              string
	model            string
	noAI             bool
	yes              bool
	includeNames     bool
	maxAIFiles       int
	concurrency      int
	maxFileSize      int64
	salt             string
	inputs           Inputs
	github           bool
	aiFiles          bool
	noCommitMessages bool
	githubRepo       string
	githubToken      string
	multi            bool
	agentPrompt      bool              // agent mode: GitHub counts required, leave a brief for the coding agent
	agentAnswer      string            // the agent's description for this folder
	agentAnswers     map[string]string // the agent's descriptions by repository name (many repositories)
	fromState        bool              // finish: use the scan saved by `scan --agent` instead of scanning again
}

func usage() {
	fmt.Fprintf(os.Stderr, `codebase-report %s

Describes a codebase without sharing its code. Runs entirely on this machine;
the only network calls go to the AI provider you choose.

Usage:
  codebase-report                 open the point-and-click page in your browser
  codebase-report scan <path> [flags]
  codebase-report repos <folder>  list the repositories found (names only)
  codebase-report about           make about.txt for the four required details
  codebase-report finish --out DIR  add a coding agent's descriptions and rebuild (see AGENTS.md)
  codebase-report version

Coding-agent flow: scan <path> --agent --about about.txt [--only a,b] makes the report,
requires GitHub counts and writes ai-prompt.txt; finish then adds ai-answer.txt.

Flags:
  --out DIR            where to write report.md and report.json (default ./codebase-report-out)
  --llm PROVIDER       anthropic | openai | gemini (default openai)
  --model NAME         model name (default depends on provider)
  --ai                 add an AI description. Off by default; needs an API key. Sends only
                       names and counts (languages, folder and library names), never code
  --no-commit-messages leave commit descriptions out of the git history (dates, counts and branches stay)
  --ai-files           with --ai: also send source files and docs for a summary of each file
                       (this sends your code to the AI provider)
  --no-ai              the default; kept so older commands still work. No network calls at all
  --yes                don't ask before sending files to the AI provider
  --include-names      include contributor names (default: hashed IDs only)
  --max-ai-files N     cap on files sent for AI summaries, largest first (default 500)
  --concurrency N      parallel AI requests (default 4)
  --max-file-size MB   skip files larger than this (default 1)

Pull requests (optional; the only other network call, to api.github.com):
  --github             count pull requests from GitHub. Uses your GitHub CLI login or the
                       GITHUB_TOKEN environment variable; a read-only token is enough
  --github-repo NAME   owner/name if it can't be worked out from the git remote

Facts only you know (optional, go into the inventory row):
  --description TEXT   what the codebase does
  --domain TAGS        business domain tags, separated by semicolons
  --scope TEXT         "single repository" (default) or "multi-repository product"
  --repos N            number of repositories this report covers
  --exclusivity TEXT   exclusive | non-exclusive | either
  --price USD          asking price
  --notes TEXT         anything else a buyer should know

API keys are read from a .env file next to the program (OPENAI_API_KEY=...,
ANTHROPIC_API_KEY=... or GEMINI_API_KEY=...), or from the same environment variables.
`, version)
}

func main() {
	if len(os.Args) < 2 {
		runtimeUI() // double-clicked: open the browser page
		return
	}
	switch os.Args[1] {
	case "ui":
		runtimeUI()
		return
	case "repos":
		cmdRepos(os.Args[2:])
		return
	case "about":
		cmdAbout(os.Args[2:])
		return
	case "finish":
		runFinish(os.Args[2:])
		return
	case "version", "--version", "-v":
		fmt.Println("codebase-report", version)
		return
	case "scan":
	default:
		usage()
		os.Exit(2)
	}

	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	fs.Usage = usage
	var o options
	var maxMB int
	fs.StringVar(&o.out, "out", "codebase-report-out", "")
	fs.StringVar(&o.llm, "llm", "openai", "")
	fs.StringVar(&o.model, "model", "", "")
	var useAI bool
	fs.BoolVar(&useAI, "ai", false, "")
	fs.BoolVar(&o.aiFiles, "ai-files", false, "")
	fs.BoolVar(&o.noCommitMessages, "no-commit-messages", false, "")
	fs.BoolVar(&o.noAI, "no-ai", false, "")
	fs.BoolVar(&o.yes, "yes", false, "")
	fs.BoolVar(&o.includeNames, "include-names", false, "")
	fs.IntVar(&o.maxAIFiles, "max-ai-files", 500, "")
	fs.IntVar(&o.concurrency, "concurrency", 4, "")
	fs.IntVar(&maxMB, "max-file-size", 1, "")
	fs.StringVar(&o.salt, "salt", "", "")
	fs.BoolVar(&o.github, "github", false, "")
	fs.StringVar(&o.githubRepo, "github-repo", "", "")
	fs.StringVar(&o.inputs.Description, "description", "", "")
	fs.StringVar(&o.inputs.DomainTags, "domain", "", "")
	fs.StringVar(&o.inputs.Scope, "scope", "", "")
	fs.IntVar(&o.inputs.RepoCount, "repos", 0, "")
	fs.StringVar(&o.inputs.Exclusivity, "exclusivity", "", "")
	fs.StringVar(&o.inputs.Price, "price", "", "")
	fs.StringVar(&o.inputs.Notes, "notes", "", "")
	fs.StringVar(&o.inputs.CompanyType, "company-type", "", "")
	fs.StringVar(&o.inputs.Industry, "industry", "", "")
	fs.StringVar(&o.inputs.Region, "region", "", "")
	fs.StringVar(&o.inputs.RightsBasis, "rights", "", "")
	var agentMode bool
	var aboutFile, onlyNames string
	fs.BoolVar(&agentMode, "agent", false, "")
	fs.StringVar(&aboutFile, "about", "", "")
	fs.StringVar(&onlyNames, "only", "", "")

	// Allow the path before or after flags.
	args := os.Args[2:]
	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			os.Exit(2)
		}
		args = fs.Args()
		if len(args) > 0 {
			positional = append(positional, args[0])
			args = args[1:]
		}
	}
	if len(positional) != 1 {
		fmt.Fprintln(os.Stderr, "error: give exactly one path to scan")
		usage()
		os.Exit(2)
	}
	o.noAI = o.noAI || !(useAI || o.aiFiles) // AI is opt-in
	o.root = positional[0]
	o.maxFileSize = int64(maxMB) << 20
	var only []string
	for _, n := range strings.Split(onlyNames, ",") {
		if n = strings.TrimSpace(n); n != "" {
			only = append(only, n)
		}
	}
	if agentMode {
		runAgentScan(o, only, aboutFile)
		return
	}
	if aboutFile != "" {
		if _, err := readAbout(aboutFile, &o.inputs); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(2)
		}
	}

	if abs, err := filepath.Abs(o.root); err == nil {
		if repos := findRepos(abs); !(len(repos) == 1 && repos[0] == abs) && len(repos) > 0 {
			if repos = filterRepos(repos, only); len(repos) == 0 {
				fmt.Fprintln(os.Stderr, "error: none of the --only names match a repository.")
				os.Exit(2)
			}
			logf("Found %d repositories under %s", len(repos), abs)
			if _, err := runMany(o, repos); err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(1)
			}
			return
		}
	}
	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(o options) error {
	_, err := runReport(o)
	return err
}

// runReport makes the report for one folder and returns it.
func runReport(o options) (*Report, error) {
	root, err := filepath.Abs(o.root)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", o.root)
	}

	if o.fromState && o.agentAnswer != "" {
		if st := loadScanState(o.out, root); st != nil {
			return finishFromState(o, root, st)
		}
		logf("      No saved scan for %s, so its folder is scanned again.", filepath.Base(root))
	}

	var provider Provider
	if !o.noAI {
		provider, err = NewProvider(o.llm, o.model)
		if err != nil {
			return nil, fmt.Errorf("%v (or leave out --ai)", err)
		}
	}

	start := time.Now()
	logf("[1/5] Scanning files in %s", root)
	sc := NewScanner(root, o.maxFileSize)
	if err := sc.Walk(); err != nil {
		return nil, err
	}
	logf("      %d files, %d lines of code", sc.Totals.Files, sc.Totals.Code)

	logf("[2/5] Reading dependency manifests")
	deps, depNotes := ParseManifests(root, sc.ManifestPaths)
	sc.Det.AddDependencies(deps)

	logf("[3/5] Reading git history")
	gitStats, gitNote := ReadGit(root, o.salt, o.includeNames, !o.noCommitMessages)

	r := BuildReport(root, sc, deps, gitStats)
	r.Linked = readSubmodules(root)
	r.Folders = buildFolders(sc.Dirs, sc.Files)
	if o.inputs.ShareDocs {
		r.excerpts = buildExcerpts(root, sc.Files)
	}
	r.AgentFiles = agentSignals(root, sc.Files)
	if o.github && o.agentPrompt && !isGitDir(root) {
		r.ghStatus = "skipped: no .git folder"
		r.Notes = append(r.Notes, "GitHub counts were skipped: this folder has no .git folder.")
		logf("      GitHub counts skipped for %s: it has no .git folder.", filepath.Base(root))
	} else if o.github {
		repo := strings.TrimSpace(o.githubRepo)
		if repo == "" {
			repo = detectGitHubRepo(root)
		}
		if repo != "" {
			logf("      Reading pull requests from GitHub (%s)", repo)
		}
		if repo == "" {
			if o.multi {
				logf("      No GitHub call for %s: it has no GitHub remote, so there are no pull request counts.", filepath.Base(root))
			} else {
				logf("      WARNING: Pull requests were skipped: could not tell which GitHub repository this is. Type it as owner/name.")
			}
			r.Notes = append(r.Notes, "Pull requests were skipped: the GitHub repository could not be worked out from the git remote.")
			r.ghStatus = "skipped: no GitHub remote"
		} else if prs, err := ReadPullRequests(context.Background(), repo, githubToken(o.githubToken)); err != nil {
			logf("      WARNING: Pull requests were skipped: %v", err)
			r.Notes = append(r.Notes, "Pull requests were skipped: "+err.Error()+".")
			r.ghStatus = "FAILED: " + err.Error()
		} else {
			r.PRs = prs
			r.ghStatus = "ok"
			if m, err := ReadRepoMeta(context.Background(), repo, githubToken(o.githubToken)); err != nil {
				logf("      WARNING: GitHub repository details were skipped: %v", err)
				r.Notes = append(r.Notes, "GitHub repository details (public or private, fork) were skipped: "+err.Error()+".")
			} else {
				r.Origin = m
			}
		}
	}
	logf("      Working out token counts, activity and coverage")
	if applyExactTokens(r) {
		logf("      Counted tokens with the o200k_base tokenizer")
	}
	r.Analytics = BuildAnalytics(root, r)
	r.Qualification = BuildQualification(r)
	sampleLimit := 0
	if o.inputs.ShareSample {
		sampleLimit = sampleMaxFiles
	}
	r.FileSample = BuildFileSample(r, o.salt+filepath.Base(root), sampleShare, sampleLimit)
	r.inputs = o.inputs
	r.outDir = o.out
	r.codeRoot = root
	r.askSample = o.inputs.ShareSample && o.agentPrompt
	r.Notes = append(r.Notes, depNotes...)
	if gitNote != "" {
		r.Notes = append(r.Notes, gitNote)
	}

	var aiSent string
	if o.agentAnswer != "" {
		if applyMetadataAnswer(r, o.agentAnswer) {
			logf("[4/5] AI description written by your coding agent from names and counts")
			warnDescriptionFigures(r, o.agentAnswer)
			aiSent = metadataPrompt(r)
			r.AI = &AIUsage{Provider: "the seller's coding agent", Model: "coding agent", Mode: "names and counts only"}
			r.Notes = append(r.Notes, "The description was written by the seller's own coding agent from names and counts only (see what-was-sent-to-ai.txt).")
		} else {
			r.Notes = append(r.Notes, "The coding agent's description could not be read, so it was left out.")
		}
	} else if provider != nil && !o.aiFiles {
		logf("[4/5] AI description from names and counts with %s (%s)", provider.Name(), provider.Model())
		ai := NewAIRunner(provider, o.concurrency)
		msg := fmt.Sprintf("This sends only names and counts (languages, folder names, library names) to %s. No source code and no file contents.", provider.Name())
		if !o.yes && !confirm(msg+" Continue? [y/N] ") {
			logf("      Skipped the AI description.")
			r.Notes = append(r.Notes, "The AI description was skipped at the user's request.")
		} else {
			logf("      %s", msg)
			aiSent = ai.RunMetadata(context.Background(), r)
			r.AI = ai.Usage()
			if u := r.AI; u.Failed > 0 {
				msg := fmt.Sprintf("The AI description failed (%s). Run again to retry.", u.FirstError)
				logf("      WARNING: %s", msg)
				r.Notes = append(r.Notes, msg)
			}
		}
	} else if provider != nil {
		logf("[4/5] AI summaries of file contents with %s (%s)", provider.Name(), provider.Model())
		ai := NewAIRunner(provider, o.concurrency)
		toSend, docs := ai.Plan(r, o.maxAIFiles)
		var bytes int64
		for _, f := range toSend {
			bytes += f.Bytes
		}
		for _, d := range docs {
			bytes += d.bytes
		}
		msg := fmt.Sprintf("This will send %d source files and %d docs (%.1f MB) to %s for summaries. Nothing is sent anywhere else.",
			len(toSend), len(docs), float64(bytes)/(1<<20), provider.Name())
		if !o.yes && !confirm(msg+" Continue? [y/N] ") {
			logf("      Skipped AI summaries.")
			r.Notes = append(r.Notes, "AI summaries were skipped at the user's request.")
		} else {
			if o.yes {
				logf("      %s", msg)
			}
			ai.Run(context.Background(), r, toSend, docs)
			r.AI = ai.Usage()
			if u := r.AI; u.Failed > 0 {
				msg := fmt.Sprintf("%d of %d AI requests failed (first error: %s). Run again to retry only the failed ones.", u.Failed, u.Requests, u.FirstError)
				logf("      WARNING: %s", msg)
				r.Notes = append(r.Notes, msg)
			}
			if len(toSend) < countSummarisable(r.Files) {
				r.Notes = append(r.Notes, fmt.Sprintf("Only the %d largest source files got an AI summary (limit set by --max-ai-files).", len(toSend)))
			}
		}
	} else {
		logf("[4/5] AI summaries skipped (turn on with --ai)")
	}

	if o.agentPrompt && o.agentAnswer == "" {
		// scan --agent: keep the finished analysis so finish need not scan again
		if err := os.MkdirAll(o.out, 0o755); err == nil {
			if err := saveScanState(o.out, root, r); err != nil {
				logf("      Could not save the scan for a faster finish: %v (finish will scan again)", err)
			}
		}
	}
	logf("[5/5] Leak check and writing report")
	if o.inputs.ShareSample && (o.agentAnswer != "" || !o.agentPrompt) {
		if err := shareSample(root, o.out, r, o.salt+filepath.Base(root)); err != nil {
			return nil, err
		}
		shareDocs(root, o.out, r)
		if s := r.SampleShare; s != nil {
			logf("      Sample: %d files copied, %d left out; %d documentation files copied", s.Files, s.LeftOut, len(s.DocFiles))
		}
	}
	if err := WriteReport(r, sc.Leak, o.out); err != nil {
		return nil, err
	}
	if o.agentPrompt && o.agentAnswer == "" {
		if o.inputs.ShareSample {
			if err := writeSampleCandidates(o.out, r, o.salt+filepath.Base(root)); err != nil {
				logf("      Could not write the sample candidate list: %v", err)
			}
		}
		r.agentPrompt = metadataPrompt(r)
	}
	if aiSent != "" {
		who := "the AI provider"
		if o.agentAnswer != "" {
			who = "the seller's coding agent"
		}
		writeFileAtomic(filepath.Join(o.out, "what-was-sent-to-ai.txt"), []byte("This is the complete text sent to "+who+". It holds names and counts only.\n\n"+aiSent+"\n"))
	}
	if err := writeExports(o.out, zipFileName(o.root)); err != nil {
		logf("      Could not make the PDF, Excel or zip files: %v (report.md and report.json are fine)", err)
	}
	logf("Done in %s. Review %s before sharing it.", time.Since(start).Round(time.Second), filepath.Join(o.out, "report.md"))
	return r, nil
}

// logHook and progressHook let the browser UI show what the run is doing.
var (
	logHook      func(string)
	progressHook func(string)
)

func logf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	if logHook != nil {
		logHook(strings.TrimSpace(fmt.Sprintf(format, a...)))
	}
}

func confirm(prompt string) bool {
	fmt.Fprint(os.Stderr, prompt)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(os.Stderr)
		return false
	}
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}

func orDash(s string) string {
	if s == "" {
		return "unknown repository"
	}
	return s
}
