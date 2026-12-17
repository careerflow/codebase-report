package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// A scan in agent mode saves its finished analysis in scan-state.json inside each
// report folder. `finish` then adds the agent's description to that saved analysis
// instead of scanning the code folder again. The file holds what the report already
// holds (counts, names, lists), before the leak check has run, so it is a working
// file: it is never put in a zip and never uploaded.
const stateFile = "scan-state.json"

type scanState struct {
	Version  string  `json:"version"`
	Root     string  `json:"root"`
	GhStatus string  `json:"github_status"`
	Report   *Report `json:"report"`
	// Excerpts is README text the seller agreed to show their agent. Working file only.
	Excerpts []DocExcerpt `json:"excerpts,omitempty"`
}

func saveScanState(dir, root string, r *Report) error {
	js, err := json.Marshal(scanState{Version: version, Root: root, GhStatus: r.ghStatus, Report: r, Excerpts: r.excerpts})
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, stateFile), js)
}

// loadScanState returns the saved analysis, or nil when there is none for this folder
// and tool version (finish then scans again, as it always used to).
func loadScanState(dir, root string) *scanState {
	data, err := os.ReadFile(filepath.Join(dir, stateFile))
	if err != nil {
		return nil
	}
	var st scanState
	if json.Unmarshal(data, &st) != nil || st.Report == nil || st.Version != version || st.Root != root {
		return nil
	}
	return &st
}

// hitLeak holds the source lines that a look at the code folder found inside the text of
// a report. It answers the same two questions as LeakIndex.
type hitLeak struct{ hits []string }

func (h hitLeak) Find(s string) []string {
	var out []string
	for _, x := range h.hits {
		if strings.Contains(s, x) {
			out = append(out, x)
		}
	}
	return out
}

func (h hitLeak) Redact(s string) (string, int) {
	hits := h.Find(s)
	for _, x := range hits {
		s = strings.ReplaceAll(s, x, "[removed: matched source code]")
	}
	return s, len(hits)
}

func hash20(s string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}

// sourceLeakHits returns every source line (20 or more characters, trimmed) of the code
// folder that appears inside any of texts. It reads the files by the same rules as a scan
// (Walk) but skips the slow detection, so nothing about the code is kept: only the lines
// that were found in the report text, which the leak check then removes.
func sourceLeakHits(root string, maxSize int64, texts []string) ([]string, error) {
	windows := map[uint64]struct{}{}
	for _, t := range texts {
		for i := 0; i+leakMinLen <= len(t); i++ {
			windows[hash20(t[i:i+leakMinLen])] = struct{}{}
		}
	}
	found := map[string]bool{}
	sc := NewScanner(root, maxSize)
	sc.sink = func(data []byte) {
		for _, raw := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(raw)
			if len(t) < leakMinLen || found[t] {
				continue
			}
			if _, ok := windows[hash20(t[:leakMinLen])]; !ok {
				continue
			}
			for _, x := range texts {
				if strings.Contains(x, t) {
					found[t] = true
					break
				}
			}
		}
	}
	if err := sc.Walk(); err != nil {
		return nil, err
	}
	hits := make([]string, 0, len(found))
	for h := range found {
		hits = append(hits, h)
	}
	sort.Strings(hits)
	return hits, nil
}

// watchedTexts is every piece of text WriteReport will check for source lines.
func watchedTexts(r *Report) []string {
	var ts []string
	for _, f := range r.Files {
		if f.Purpose != "" {
			ts = append(ts, f.Purpose)
		}
	}
	for _, d := range r.Docs {
		if d.Summary != "" {
			ts = append(ts, d.Summary)
		}
	}
	if r.Overview != "" {
		ts = append(ts, r.Overview)
	}
	if r.Git != nil {
		for _, c := range r.Git.CommitList {
			ts = append(ts, c.Subject)
		}
	}
	row := BuildInventory(r, r.inputs)
	saved := r.Inventory
	r.Inventory = &row
	ts = append(ts, renderMarkdown(r))
	r.Inventory = saved
	return ts
}

// finishFromState is the second half of a report, from the saved analysis: add the
// agent's description, run the leak check, write the report files and the exports.
func finishFromState(o options, root string, st *scanState) (*Report, error) {
	start := time.Now()
	r := st.Report
	r.Version = version
	r.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	r.inputs = o.inputs
	r.ghStatus = st.GhStatus
	r.excerpts = st.Excerpts
	r.outDir = o.out
	r.codeRoot = root
	r.askSample = o.inputs.ShareSample
	logf("[1/3] Using the saved scan of %s (no need to read the code folder again)", root)

	var aiSent string
	if applyMetadataAnswer(r, o.agentAnswer) {
		logf("[2/3] AI description written by your coding agent from names and counts")
		warnDescriptionFigures(r, o.agentAnswer)
		aiSent = metadataPrompt(r)
		r.AI = &AIUsage{Provider: "the seller's coding agent", Model: "coding agent", Mode: "names and counts only"}
		r.Notes = append(r.Notes, "The description was written by the seller's own coding agent from names and counts only (see what-was-sent-to-ai.txt).")
	} else {
		r.Notes = append(r.Notes, "The coding agent's description could not be read, so it was left out.")
	}

	logf("[3/3] Leak check and writing report")
	hits, err := sourceLeakHits(root, o.maxFileSize, watchedTexts(r))
	if err != nil {
		return nil, err
	}
	if o.inputs.ShareSample {
		if err := shareSample(root, o.out, r, o.salt+filepath.Base(root)); err != nil {
			return nil, err
		}
		shareDocs(root, o.out, r)
		if s := r.SampleShare; s != nil {
			logf("      Sample: %d files copied, %d left out; %d documentation files copied", s.Files, s.LeftOut, len(s.DocFiles))
		}
	}
	if err := WriteReport(r, hitLeak{hits}, o.out); err != nil {
		return nil, err
	}
	if aiSent != "" {
		writeFileAtomic(filepath.Join(o.out, "what-was-sent-to-ai.txt"), []byte("This is the complete text sent to the seller's coding agent. It holds names and counts only.\n\n"+aiSent+"\n"))
	}
	if err := writeExports(o.out, zipFileName(o.root)); err != nil {
		logf("      Could not make the PDF, Excel or zip files: %v (report.md and report.json are fine)", err)
	}
	logf("Done in %s. Review %s before sharing it.", time.Since(start).Round(time.Second), filepath.Join(o.out, "report.md"))
	return r, nil
}

// checkAnswersOnly lists the warnings for every answer in seconds. It reads only the
// saved scans, writes nothing, and skips the leak check, so a description that matches a
// source line is still found only by the full `finish`.
func checkAnswersOnly(dir string, rc runConfig, answers map[string]string) {
	dirs := []string{dir}
	repos := []string{rc.Path}
	names := rc.Names
	if rc.Multi {
		dirs, repos, names = nil, rc.Repos, repoOutNames(rc.Repos)
		for _, n := range names {
			dirs = append(dirs, filepath.Join(dir, n))
		}
	}
	bad, skipped := 0, 0
	for i, d := range dirs {
		st := loadScanState(d, repos[i])
		if st == nil || i >= len(names) {
			skipped++
			continue
		}
		r := st.Report
		r.excerpts = st.Excerpts
		text := answers[names[i]]
		if !applyMetadataAnswer(r, text) {
			fmt.Printf("CHECK: %s: the answer could not be read\n", names[i])
			bad++
			continue
		}
		ws := append(append(descriptionFigureWarnings(r, text), excerptCopyWarnings(r, text)...), hedgeWarnings(r, text)...)
		for _, w := range ws {
			fmt.Println("CHECK:", w)
		}
		if len(ws) > 0 {
			bad++
		}
	}
	fmt.Printf("\nChecked %d answers: %d need a rewrite", len(dirs)-skipped, bad)
	if skipped > 0 {
		fmt.Printf(" (%d had no saved scan and were skipped)", skipped)
	}
	fmt.Println(". The leak check runs only in the full `finish`.")
	if bad > 0 {
		exitFunc(1)
	}
}
