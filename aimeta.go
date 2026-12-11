package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// metadataPrompt builds the only text sent to the AI in the default mode. It is
// made of names and counts the report already lists: languages, folder names,
// library and service names. It contains no source code and no file contents.
func metadataPrompt(r *Report) string {
	var sb strings.Builder
	sb.WriteString("Facts about a software codebase (names and counts only; no code is included):\n")
	fmt.Fprintf(&sb, "- %d files, %d lines of code, %d test files\n", r.Totals.Files, r.Totals.Code, r.Quality.TestFiles)
	if q := r.Qualification; q != nil {
		fmt.Fprintf(&sb, "- about %d tokens of counted source\n", q.CountedTokens)
	}
	for i, l := range r.Languages {
		if i == 8 {
			break
		}
		fmt.Fprintf(&sb, "- language %s: %d lines of code\n", l.Language, l.Code)
	}
	if g := r.Git; g != nil {
		fmt.Fprintf(&sb, "- history %s to %s, %d commits, %d contributors\n", g.FirstCommit, g.LastCommit, g.Commits, g.Contributors)
	}
	if len(r.Dependencies) > 0 {
		seen := map[string]bool{}
		var names []string
		for _, d := range r.Dependencies {
			if !d.Dev && !seen[d.Name] {
				seen[d.Name] = true
				names = append(names, d.Name)
			}
		}
		sort.Strings(names)
		if len(names) > 80 {
			names = names[:80]
		}
		sb.WriteString("- libraries used: " + strings.Join(names, ", ") + "\n")
	}
	list := func(label string, fs []Finding) {
		if len(fs) == 0 {
			return
		}
		var names []string
		for _, f := range fs {
			names = append(names, f.Name+" ("+f.Category+")")
		}
		sb.WriteString("- " + label + ": " + strings.Join(names, ", ") + "\n")
	}
	list("external services", r.Services)
	list("frameworks and data stores", r.Stack)
	if len(r.Quality.CI) > 0 {
		sb.WriteString("- CI: " + strings.Join(r.Quality.CI, ", ") + "\n")
	}
	if len(r.Quality.Infrastructure) > 0 {
		sb.WriteString("- infrastructure: " + strings.Join(r.Quality.Infrastructure, ", ") + "\n")
	}
	sb.WriteString("\nFolders (name and number of files):\n" + folderTree(r.Files))
	sb.WriteString(`
From these facts only, write a short description of what this codebase probably is. Reply in exactly this format, with no code and no extra text:
DESCRIPTION: two or three plain sentences saying what the product does, who likely uses it and how it is built
DOMAIN: three to six business domain and product type tags, most specific first, separated by semicolons
COMPONENTS:
- three to six bullets naming the main parts, judged from folder and library names
Say "probably" where you are inferring. Do not invent company names.`)
	return sb.String()
}

// RunMetadata asks the AI one question built from names and counts. It returns the
// exact text that was sent, so the seller can see it.
func (a *AIRunner) RunMetadata(ctx context.Context, r *Report) string {
	a.usage.Mode = "names and counts only"
	prompt := metadataPrompt(r)
	key := sha256.Sum256([]byte(prompt))
	text := a.ask(ctx, "meta", hex.EncodeToString(key[:]), prompt, 600)
	a.cache.save()
	applyMetadataAnswer(r, text)
	return prompt
}

// applyMetadataAnswer puts a DESCRIPTION / DOMAIN / COMPONENTS answer into the report.
func applyMetadataAnswer(r *Report, text string) bool {
	desc, tags, comps := parseMetadataAnswer(text)
	if desc == "" {
		return false
	}
	var ov strings.Builder
	ov.WriteString("#### Purpose\n- " + desc + "\n")
	if len(comps) > 0 {
		ov.WriteString("#### Main components\n")
		for _, c := range comps {
			ov.WriteString("- " + c + "\n")
		}
	}
	r.Overview = strings.TrimSpace(ov.String())
	r.AIDomainTags = tags
	return true
}

func parseMetadataAnswer(s string) (desc, tags string, comps []string) {
	inComps := false
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(strings.ToUpper(line), "DESCRIPTION:"):
			desc, inComps = strings.TrimSpace(line[len("DESCRIPTION:"):]), false
		case strings.HasPrefix(strings.ToUpper(line), "DOMAIN:"):
			tags, inComps = strings.TrimSpace(line[len("DOMAIN:"):]), false
		case strings.HasPrefix(strings.ToUpper(line), "COMPONENTS:"):
			inComps = true
		case inComps && strings.HasPrefix(line, "- "):
			comps = append(comps, strings.TrimSpace(line[2:]))
		}
	}
	return
}
