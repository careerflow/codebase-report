package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const systemPrompt = `You help write a due-diligence report about a software codebase for a potential buyer.
The buyer must not receive any source code. Never quote code, never reproduce lines or strings from the input,
and never include secrets, keys, credentials, internal URLs, email addresses or personal names.
Describe what things do in plain English.`

type AIUsage struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	Mode          string `json:"mode"`
	FilesSent     int    `json:"files_sent"`
	DocsSent      int    `json:"docs_sent"`
	Requests      int    `json:"requests"`
	CachedResults int    `json:"cached_results"`
	Failed        int    `json:"failed_requests"`
	FirstError    string `json:"first_error,omitempty"`
	InputTokens   int    `json:"input_tokens"`
	OutputTokens  int    `json:"output_tokens"`
}

type AIRunner struct {
	p     Provider
	conc  int
	mu    sync.Mutex
	usage AIUsage
	cache *summaryCache
}

func NewAIRunner(p Provider, conc int) *AIRunner {
	if conc < 1 {
		conc = 1
	}
	return &AIRunner{p: p, conc: conc, usage: AIUsage{Provider: p.Name(), Model: p.Model()}, cache: loadCache()}
}

func (a *AIRunner) Usage() *AIUsage {
	u := a.usage
	return &u
}

func countSummarisable(files []*FileInfo) int {
	n := 0
	for _, f := range files {
		if f.Kind == kindCode && f.Code > 0 {
			n++
		}
	}
	return n
}

// Plan picks the files and docs that will be sent, largest code files first.
func (a *AIRunner) Plan(r *Report, maxFiles int) ([]*FileInfo, []*DocInfo) {
	var code []*FileInfo
	for _, f := range r.Files {
		if f.Kind == kindCode && f.Code > 0 {
			code = append(code, f)
		}
	}
	sort.SliceStable(code, func(i, j int) bool { return code[i].Code > code[j].Code })
	if maxFiles >= 0 && len(code) > maxFiles {
		code = code[:maxFiles]
	}
	docs := r.Docs
	if len(docs) > 40 {
		docs = docs[:40]
	}
	return code, docs
}

func (a *AIRunner) Run(ctx context.Context, r *Report, files []*FileInfo, docs []*DocInfo) {
	a.usage.Mode = "file contents sent for per-file summaries"
	a.usage.FilesSent = len(files)
	a.usage.DocsSent = len(docs)

	total := len(files) + len(docs)
	done := 0
	progress := func() {
		a.mu.Lock()
		done++
		fmt.Fprintf(os.Stderr, "\r      %d/%d summarised", done, total)
		if progressHook != nil {
			progressHook(fmt.Sprintf("Summarising files: %d of %d", done, total))
		}
		a.mu.Unlock()
	}

	jobs := make(chan func(), a.conc)
	var wg sync.WaitGroup
	for i := 0; i < a.conc; i++ {
		go func() {
			for j := range jobs {
				j()
				wg.Done()
			}
		}()
	}
	for _, f := range files {
		f := f
		wg.Add(1)
		jobs <- func() {
			f.Purpose = a.fileSummary(ctx, f)
			progress()
		}
	}
	for _, d := range docs {
		d := d
		wg.Add(1)
		jobs <- func() {
			d.Summary = a.docSummary(ctx, d)
			progress()
		}
	}
	wg.Wait()
	close(jobs)
	fmt.Fprintln(os.Stderr)

	fmt.Fprintln(os.Stderr, "      Writing the overview")
	r.Overview = a.overview(ctx, r)
	a.cache.save()
}

func (a *AIRunner) ask(ctx context.Context, kind, cacheInput, prompt string, maxTokens int) string {
	key := cacheKey(a.p.Name(), a.p.Model(), kind, cacheInput)
	if v, ok := a.cache.get(key); ok {
		a.mu.Lock()
		a.usage.CachedResults++
		a.mu.Unlock()
		return v
	}
	text, in, out, err := a.p.Complete(ctx, systemPrompt, prompt, maxTokens)
	a.mu.Lock()
	a.usage.Requests++
	a.usage.InputTokens += in
	a.usage.OutputTokens += out
	if err != nil {
		a.usage.Failed++
		if a.usage.FirstError == "" {
			a.usage.FirstError = truncate(err.Error(), 200)
		}
	}
	a.mu.Unlock()
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n      AI request failed: %v\n", err)
		return ""
	}
	text = cleanAI(text)
	if text != "" {
		a.cache.set(key, text)
	}
	return text
}

func (a *AIRunner) fileSummary(ctx context.Context, f *FileInfo) string {
	data, err := os.ReadFile(f.abs)
	if err != nil {
		return ""
	}
	content := truncate(string(data), 12000)
	prompt := fmt.Sprintf("File: %s (%s, %d lines)\n\n<file>\n%s\n</file>\n\n"+
		"In one sentence of at most 25 words, say what this file does. Reply with the sentence only.",
		f.Path, f.Language, f.Lines, content)
	return firstLine(a.ask(ctx, "file", f.hash, prompt, 120))
}

func (a *AIRunner) docSummary(ctx context.Context, d *DocInfo) string {
	data, err := os.ReadFile(d.abs)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	prompt := fmt.Sprintf("Document: %s\n\n<doc>\n%s\n</doc>\n\n"+
		"Summarise what this document says in at most 3 sentences, in your own words. Do not copy sentences from it. "+
		"Reply with the summary only.", d.Path, truncate(string(data), 15000))
	return a.ask(ctx, "doc", hex.EncodeToString(sum[:]), prompt, 250)
}

// overview builds the whole-repo description from summaries, never from raw code.
func (a *AIRunner) overview(ctx context.Context, r *Report) string {
	var lines []string
	for _, f := range r.Files {
		if f.Purpose != "" {
			lines = append(lines, f.Path+": "+f.Purpose)
		}
	}
	fileText := strings.Join(lines, "\n")
	if len(fileText) > 60000 {
		fileText = a.folderSummaries(ctx, r.Files)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Repository facts:\n- %d files, %d lines of code\n", r.Totals.Files, r.Totals.Code)
	for i, l := range r.Languages {
		if i == 6 {
			break
		}
		fmt.Fprintf(&sb, "- %s: %d lines\n", l.Language, l.Code)
	}
	if len(r.Stack) > 0 {
		var names []string
		for _, s := range r.Stack {
			names = append(names, s.Name+" ("+s.Category+")")
		}
		sb.WriteString("- Frameworks and data stores detected: " + strings.Join(names, ", ") + "\n")
	}
	if len(r.Services) > 0 {
		var names []string
		for _, s := range r.Services {
			names = append(names, s.Name)
		}
		sb.WriteString("- External services detected: " + strings.Join(names, ", ") + "\n")
	}
	sb.WriteString("\nFolders:\n" + folderTree(r.Files) + "\n")
	for _, d := range r.Docs {
		if d.Summary != "" {
			sb.WriteString("\nDoc " + d.Path + ": " + d.Summary)
		}
	}
	sb.WriteString("\n\nWhat each file does:\n" + fileText)
	sb.WriteString(`

Write an overview of this codebase in Markdown using exactly these level-4 headings, in this order:
#### Purpose
#### Main components
#### Architecture
#### Key workflows
#### External integrations
#### Gaps and risks
Under each heading write 1 to 6 short bullet points. Plain English only: no code, no code blocks, no file contents.`)
	key := sha256.Sum256([]byte(sb.String()))
	return a.ask(ctx, "overview", hex.EncodeToString(key[:]), sb.String(), 1500)
}

// folderSummaries condenses file summaries per top-level folder when there are too many.
func (a *AIRunner) folderSummaries(ctx context.Context, files []*FileInfo) string {
	groups := map[string][]string{}
	for _, f := range files {
		if f.Purpose == "" {
			continue
		}
		parts := strings.SplitN(f.Path, "/", 3)
		g := "(root)"
		if len(parts) == 2 {
			g = parts[0]
		} else if len(parts) == 3 {
			g = parts[0] + "/" + parts[1]
		}
		groups[g] = append(groups[g], f.Path+": "+f.Purpose)
	}
	names := make([]string, 0, len(groups))
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)
	out := make([]string, len(names))
	var wg sync.WaitGroup
	sem := make(chan struct{}, a.conc)
	for i, g := range names {
		wg.Add(1)
		go func(i int, g string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			text := truncate(strings.Join(groups[g], "\n"), 40000)
			prompt := "Folder " + g + " contains files that do the following:\n" + text +
				"\n\nIn 2 to 3 sentences, say what this folder does as a whole. Reply with the summary only."
			key := sha256.Sum256([]byte(prompt))
			out[i] = g + "/: " + a.ask(ctx, "folder", hex.EncodeToString(key[:]), prompt, 200)
		}(i, g)
	}
	wg.Wait()
	return truncate(strings.Join(out, "\n"), 60000)
}

func folderTree(files []*FileInfo) string {
	counts := map[string]int{}
	for _, f := range files {
		parts := strings.Split(f.Path, "/")
		if len(parts) > 1 {
			counts[parts[0]+"/"]++
		}
		if len(parts) > 2 {
			counts[parts[0]+"/"+parts[1]+"/"]++
		}
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 150 {
		keys = keys[:150]
	}
	var sb strings.Builder
	for _, k := range keys {
		indent := ""
		if strings.Count(k, "/") == 2 {
			indent = "  "
		}
		fmt.Fprintf(&sb, "%s%s (%d files)\n", indent, path.Clean(k)+"/", counts[k])
	}
	return sb.String()
}

var codeFenceRe = regexp.MustCompile("(?s)```.*?```")

func cleanAI(s string) string {
	s = codeFenceRe.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.Trim(s, "\"'` ")
	return truncate(s, 300)
}

// --- summary cache, kept in the user's cache folder so re-runs are cheap ---

type summaryCache struct {
	mu   sync.Mutex
	path string
	m    map[string]string
}

func cacheKey(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])
}

func loadCache() *summaryCache {
	c := &summaryCache{m: map[string]string{}}
	dir, err := os.UserCacheDir()
	if err != nil {
		return c
	}
	c.path = filepath.Join(dir, "codebase-report", "summaries.json")
	if data, err := os.ReadFile(c.path); err == nil {
		json.Unmarshal(data, &c.m)
	}
	return c
}

func (c *summaryCache) get(k string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[k]
	return v, ok
}

func (c *summaryCache) set(k, v string) {
	c.mu.Lock()
	c.m[k] = v
	c.mu.Unlock()
}

func (c *summaryCache) save() {
	if c.path == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	os.MkdirAll(filepath.Dir(c.path), 0o700)
	if data, err := json.Marshal(c.m); err == nil {
		os.WriteFile(c.path, data, 0o600)
	}
}
