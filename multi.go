package main

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// RepoResult is what the page and the manifest need to know about one repository.
type RepoResult struct {
	Name     string  `json:"name"`
	Language string  `json:"language"`
	Tokens   int     `json:"tokens"`
	SharePct float64 `json:"share_pct"`
	Meets    bool    `json:"meets_85_pct_rule"`
	Payout   float64 `json:"payout_usd"`
	Sample   bool    `json:"sample"`
	Error    string  `json:"error,omitempty"`

	row         *InventoryRow
	agentPrompt string
	ghStatus    string
	Dir         string `json:"-"`
}

const maxRepoDepth = 3

// findRepos returns the git repositories under root, at most maxRepoDepth folders
// down. A folder that is itself a repository is returned alone.
func findRepos(root string) []string {
	if isGitDir(root) {
		return []string{root}
	}
	var repos []string
	skip := map[string]bool{"node_modules": true, "vendor": true, ".git": true, "venv": true, ".venv": true, "target": true, "dist": true, "build": true}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || p == root {
			return nil
		}
		if skip[d.Name()] {
			return filepath.SkipDir
		}
		if rel, _ := filepath.Rel(root, p); strings.Count(filepath.ToSlash(rel), "/") >= maxRepoDepth {
			return filepath.SkipDir
		}
		if isGitDir(p) {
			repos = append(repos, p)
			return filepath.SkipDir
		}
		return nil
	})
	sort.Strings(repos)
	return repos
}

func isGitDir(p string) bool {
	_, err := os.Stat(filepath.Join(p, ".git"))
	return err == nil
}

// runMany makes one report per repository under o.out/<name>/, then a combined
// manifest.csv (one row per repository) and one zip of everything.
// repoOutNames gives each repository its report folder name: the folder name, with a
// number added when two repositories share one.
func repoOutNames(repos []string) []string {
	used := map[string]int{}
	out := make([]string, len(repos))
	for i, dir := range repos {
		name := filepath.Base(dir)
		if n := used[name]; n > 0 {
			name = fmt.Sprintf("%s-%d", name, n+1)
		}
		used[filepath.Base(dir)]++
		out[i] = name
	}
	return out
}

func runMany(o options, repos []string) ([]RepoResult, error) {
	var results []RepoResult
	shared := o.inputs
	shared.Description, shared.Price = "", ""               // these differ for every repository
	shared.RepoCount, shared.Scope = 1, "single repository" // each row describes one repository
	names := repoOutNames(repos)
	for i, dir := range repos {
		name := names[i]
		logf("Repository %d of %d: %s", i+1, len(repos), name)
		ro := o
		ro.root, ro.out, ro.inputs = dir, filepath.Join(o.out, name), shared
		ro.multi = true
		ro.githubRepo = "" // worked out from each repository's own git remote
		ro.agentAnswer = o.agentAnswers[name]
		rr := RepoResult{Name: name}
		r, err := runReport(ro)
		if err != nil {
			rr.Error = err.Error()
			logf("      WARNING: %s could not be reported: %v", name, err)
			results = append(results, rr)
			continue
		}
		if r.Inventory != nil && r.Inventory.SourceFiles == "0" {
			// Nothing to sell: no source, markup or config files. Leave it out of the
			// manifest and the zip instead of listing an empty row.
			os.RemoveAll(ro.out)
			logf("      SKIPPED: %s has no source files, so it is left out of the manifest and zip.", name)
			continue
		}
		if q := r.Qualification; q != nil {
			rr.Tokens, rr.SharePct, rr.Meets, rr.Payout = q.CountedTokens, q.SharePct, q.MeetsShareRule, q.IndicativeUSD
		}
		if len(r.Languages) > 0 {
			rr.Language = r.Languages[0].Language
		}
		rr.agentPrompt = r.agentPrompt
		rr.ghStatus = r.ghStatus
		rr.Dir = dir
		row := *r.Inventory
		row.Title = name
		rr.row = &row
		results = append(results, rr)
	}
	pickSample(results)
	if err := writeManifest(o.out, results); err != nil {
		return results, err
	}
	var made []string
	for _, rr := range results {
		made = append(made, rr.Name)
	}
	if err := zipFolder(o.out, filepath.Join(o.out, zipFileName(o.root)), made); err != nil {
		return results, err
	}
	return results, nil
}

// pickSample marks a repeatable, spread-out selection of qualifying repositories
// that together hold at least 10% of all tokens. It is a suggestion; the seller
// can swap repositories.
func pickSample(rs []RepoResult) {
	total := 0
	var names []string
	for _, r := range rs {
		total += r.Tokens
		names = append(names, r.Name)
	}
	if total == 0 {
		return
	}
	sort.Strings(names)
	seed := fnv.New32a()
	seed.Write([]byte(strings.Join(names, "|")))
	order := func(name string) uint32 {
		h := fnv.New32a()
		fmt.Fprintf(h, "%d|%s", seed.Sum32(), name)
		return h.Sum32()
	}
	groups := map[string][]int{}
	for i, r := range rs {
		if r.Error == "" && r.Meets && r.Tokens > 0 {
			groups[r.Language] = append(groups[r.Language], i)
		}
	}
	var langs []string
	weight := map[string]int{}
	for l, idx := range groups {
		langs = append(langs, l)
		sort.Slice(idx, func(a, b int) bool { return order(rs[idx[a]].Name) < order(rs[idx[b]].Name) })
		for _, i := range idx {
			weight[l] += rs[i].Tokens
		}
	}
	sort.Slice(langs, func(a, b int) bool {
		if weight[langs[a]] != weight[langs[b]] {
			return weight[langs[a]] > weight[langs[b]]
		}
		return langs[a] < langs[b]
	})
	target := (total + 9) / 10
	got := 0
	for got < target {
		picked := false
		for _, l := range langs {
			if got >= target {
				break
			}
			if idx := groups[l]; len(idx) > 0 {
				rs[idx[0]].Sample = true
				got += rs[idx[0]].Tokens
				groups[l] = idx[1:]
				picked = true
			}
		}
		if !picked {
			break
		}
	}
}

func writeManifest(out string, rs []RepoResult) error {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write(append(append([]string{}, inventoryHeaders...), "Sample (suggested)", "Report folder"))
	for _, r := range rs {
		if r.row == nil {
			continue
		}
		s := "no"
		if r.Sample {
			s = "yes"
		}
		w.Write(append(r.row.values(), s, r.Name))
	}
	w.Flush()
	return writeFileAtomic(filepath.Join(out, "manifest.csv"), b.Bytes())
}

// zipFolder zips everything under dir except the zip itself and each repository's
// own zip (its files are already there).
// zipFolder zips a report folder. When repoDirs is given, only those top-level
// folders go in, so an old report or any other folder that someone left inside
// the output folder is never uploaded by mistake.
func zipFolder(dir, dest string, repoDirs []string) error {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	keep := map[string]bool{}
	for _, n := range repoDirs {
		keep[n] = true
	}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && repoDirs != nil && filepath.Dir(p) == filepath.Clean(dir) && !keep[d.Name()] {
			return filepath.SkipDir
		}
		if err == nil && d.IsDir() {
			if rel, _ := filepath.Rel(dir, p); rel != "." && strings.Contains("/"+filepath.ToSlash(rel)+"/", "/"+sampleDirName+"/") {
				if _, err := zw.Create(filepath.ToSlash(rel) + "/"); err != nil { // keeps empty folders of the sample tree
					return err
				}
			}
			return nil
		}
		if err != nil || d.IsDir() || strings.HasSuffix(d.Name(), zipSuffix) || d.Name() == agentPromptFile || d.Name() == agentAnswerFile || d.Name() == runFile || d.Name() == stateFile || strings.HasSuffix(d.Name(), ".tmp") {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.Name() == sampleCandidatesTxt && !strings.Contains("/"+filepath.ToSlash(rel), "/"+sampleDirName+"/") {
			return nil // the agent's working list never goes in the zip
		}
		data, err := readFileRetry(p)
		if err != nil {
			return err
		}
		f, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		_, err = io.Copy(f, bytes.NewReader(data))
		return err
	})
	if err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return writeFileAtomic(dest, buf.Bytes())
}

func sampleSummary(rs []RepoResult) string {
	n, tok, all := 0, 0, 0
	for _, r := range rs {
		all += r.Tokens
		if r.Sample {
			n++
			tok += r.Tokens
		}
	}
	if all == 0 || n == 0 {
		return ""
	}
	noun := " repositories, "
	if n == 1 {
		noun = " repository, "
	}
	return strconv.Itoa(n) + noun + strconv.Itoa(tok*100/all) + "% of tokens"
}
