package main

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// LinkedRepo is a git submodule of the scanned folder. Only the folder and the
// repository name are kept: never the address, which can hold a host alias or a token.
type LinkedRepo struct {
	Path       string `json:"path"`
	Repo       string `json:"repo"`
	CheckedOut bool   `json:"checked_out"`
}

// readSubmodules lists the submodules named in .gitmodules at the top of root.
func readSubmodules(root string) []LinkedRepo {
	f, err := os.Open(filepath.Join(root, ".gitmodules"))
	if err != nil {
		return nil
	}
	defer f.Close()
	type entry struct{ path, url string }
	var all []entry
	var cur *entry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "[submodule"):
			all = append(all, entry{})
			cur = &all[len(all)-1]
		case cur != nil && strings.HasPrefix(line, "path"):
			if _, v, ok := strings.Cut(line, "="); ok {
				cur.path = strings.TrimSpace(v)
			}
		case cur != nil && strings.HasPrefix(line, "url"):
			if _, v, ok := strings.Cut(line, "="); ok {
				cur.url = strings.TrimSpace(v)
			}
		}
	}
	var out []LinkedRepo
	for _, e := range all {
		if e.path == "" {
			continue
		}
		name := repoNameFromURL(e.url)
		if name == "" {
			name = path.Base(e.path)
		}
		out = append(out, LinkedRepo{Path: filepath.ToSlash(e.path), Repo: name, CheckedOut: folderHasFiles(filepath.Join(root, e.path))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// repoNameFromURL returns only the last part of a repository address, for example
// "cf-webapp" from "https://github.com/acme/cf-webapp.git" or "git@host:acme/cf-webapp.git".
func repoNameFromURL(u string) string {
	u = strings.TrimSpace(u)
	u = strings.TrimSuffix(strings.TrimRight(u, "/"), ".git")
	if i := strings.LastIndexAny(u, "/:"); i >= 0 {
		u = u[i+1:]
	}
	return u
}

func folderHasFiles(dir string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if e.Name() != ".git" {
			return true
		}
	}
	return false
}

// agentSignals lists, by name only, the files and folders that show people use an
// AI coding agent on this code (CLAUDE.md, .cursor/, ...). Nothing is opened or read.
func agentSignals(root string, files []*FileInfo) []string {
	counts := map[string]int{}
	for _, f := range files {
		b := path.Base(f.Path)
		switch strings.ToLower(b) {
		case "claude.md", "agents.md", "gemini.md", ".cursorrules", ".windsurfrules":
			counts[b]++
		case "copilot-instructions.md":
			if strings.HasPrefix(f.Path, ".github/") {
				counts[".github/copilot-instructions.md"]++
			}
		}
	}
	for _, n := range []string{".claude", ".cursor", ".windsurf", ".mcp.json", ".aider.conf.yml"} {
		if st, err := os.Stat(filepath.Join(root, n)); err == nil {
			if st.IsDir() {
				n += "/"
			}
			if counts[n] == 0 {
				counts[n] = 1
			}
		}
	}
	var out []string
	for n, c := range counts {
		if c > 1 {
			out = append(out, fmt.Sprintf("%s (%d files)", n, c))
		} else {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

var workspaceRoots = map[string]bool{"apps": true, "packages": true, "services": true, "libs": true, "modules": true, "projects": true, "plugins": true}

// workspaceFacts describes the child projects of a monorepo (folders directly under
// apps/, packages/, services/ and similar): file counts, main languages and library
// names, so the description can say what each part is. Names and counts only.
func workspaceFacts(r *Report) string {
	type child struct {
		files int
		code  map[string]int
	}
	kids := map[string]*child{}
	for _, f := range r.Files {
		parts := strings.Split(f.Path, "/")
		if len(parts) < 3 || !workspaceRoots[parts[0]] {
			continue
		}
		key := parts[0] + "/" + parts[1]
		c := kids[key]
		if c == nil {
			c = &child{code: map[string]int{}}
			kids[key] = c
		}
		c.files++
		if f.Kind == kindCode {
			c.code[f.Language] += f.Code
		}
	}
	if len(kids) < 2 {
		return ""
	}
	keys := make([]string, 0, len(kids))
	for k := range kids {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 40 {
		keys = keys[:40]
	}
	libs := map[string][]string{}
	for _, d := range r.Dependencies {
		if d.Dev {
			continue
		}
		for _, k := range keys {
			if strings.HasPrefix(d.Manifest, k+"/") {
				libs[k] = append(libs[k], d.Name)
			}
		}
	}
	var sb strings.Builder
	sb.WriteString("Parts of this repository (the child projects of a monorepo, each with its own files):\n")
	for _, k := range keys {
		c := kids[k]
		type lc struct {
			l string
			n int
		}
		var ls []lc
		for l, n := range c.code {
			ls = append(ls, lc{l, n})
		}
		sort.Slice(ls, func(i, j int) bool {
			if ls[i].n != ls[j].n {
				return ls[i].n > ls[j].n
			}
			return ls[i].l < ls[j].l
		})
		var langs []string
		for i, x := range ls {
			if i == 3 {
				break
			}
			langs = append(langs, fmt.Sprintf("%s %d lines", x.l, x.n))
		}
		fmt.Fprintf(&sb, "- %s: %d files", k, c.files)
		if len(langs) > 0 {
			sb.WriteString("; " + strings.Join(langs, ", "))
		}
		if names := libs[k]; len(names) > 0 {
			sort.Strings(names)
			names = dedupeSorted(names)
			if len(names) > 8 {
				names = names[:8]
			}
			sb.WriteString("; libraries: " + strings.Join(names, ", "))
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func dedupeSorted(s []string) []string {
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// linkedFacts is the prompt text for submodules.
func linkedFacts(r *Report) string {
	if len(r.Linked) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("Linked repositories (git submodules). Each is a separate repository with its own report; its code is not counted here unless it is checked out:\n")
	for _, l := range r.Linked {
		state := "not checked out here"
		if l.CheckedOut {
			state = "checked out"
		}
		fmt.Fprintf(&sb, "- %s = repository %s (%s)\n", l.Path, l.Repo, state)
	}
	return sb.String()
}
