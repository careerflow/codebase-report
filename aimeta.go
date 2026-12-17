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
	srcLines, srcFiles := sourceFigures(r)
	fmt.Fprintf(&sb, "- %d source files, %d lines of code (source, markup and config only; these are the figures the report shows), %d test files\n", srcFiles, srcLines, r.Quality.TestFiles)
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
		if l := g.agentLine(); l != "" {
			sb.WriteString("- AI coding assistance seen in the history: " + l + "\n")
		}
		if g.AutomationCommits > 0 {
			fmt.Fprintf(&sb, "- %d commits were made by automation accounts (dependency and release bots), which are not AI coding\n", g.AutomationCommits)
		}
	}
	if l := r.Origin.originLine(); l != "" {
		sb.WriteString("- origin: " + l + "\n")
	} else {
		sb.WriteString("- origin: not checked (no GitHub details were read)\n")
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
	if len(r.AgentFiles) > 0 {
		sb.WriteString("- AI coding-agent files present (names only): " + strings.Join(r.AgentFiles, ", ") + "\n")
	}
	sb.WriteString("\nFolders (name and number of files):\n" + folderTree(r.Files))
	if t := workspaceFacts(r); t != "" {
		sb.WriteString("\n" + t)
	}
	if t := linkedFacts(r); t != "" {
		sb.WriteString("\n" + t)
	}
	if len(r.excerpts) > 0 {
		sb.WriteString("\nREADME and documentation excerpts, cleaned of code and links (written by the owners; paraphrase them, never copy sentences):\n")
		for _, e := range r.excerpts {
			sb.WriteString("[" + e.Path + "] " + e.Text + "\n")
		}
	}
	if r.askSample {
		sb.WriteString(sampleInstruction(r))
	}
	sb.WriteString(`
From the facts above, write a detailed description of what this codebase is. Reply in exactly this format, with no code and no extra text:
DESCRIPTION: one paragraph of five to eight plain sentences: what the product does and who uses it; how it is built (languages, frameworks, data stores, external services); what the folder layout suggests about how the code is organised; how big and how active it is
ORIGIN: one sentence from the origin line above: public or private on GitHub, and whether it is a fork or builds on an open-source project (write "not checked" if the origin line says so)
BUILT WITH AI: one or two sentences from the AI coding assistance line and the agent files above: how much of the history shows AI coding assistance (counted from commit trailers) and with which tools
SUBPROJECTS: if the facts above list parts of a monorepo or linked repositories, one entry for every one of them in the form "name: what it does", separated by semicolons; otherwise write none
AI USE: one or two sentences: does the product itself use AI (judge from the libraries and services), and are AI coding-agent files present
DOMAIN: three to six business domain and product type tags, most specific first, separated by semicolons
COMPONENTS:
- five to eight bullets naming the main parts, judged from folder and library names
State what the facts above show as plain statements (languages, sizes, libraries, services, dates, counts, origin, AI-assisted commits). Write like a confident analyst briefing a buyer: plain, direct statements only. Never use "probably", "likely", "appears", "seems", "may", "might", "suggests" or "possibly". Never mention where a fact came from: do not write "per the README", "the README says" or "according to the documentation"; just state it. If README excerpts are given, use them to say what the product does, in your own words. Say who uses the product, or why it exists, only when the facts or README excerpts show it; when they do not, describe what the code is (kind of component, stack, structure, size, activity) and stop. Never add conclusions the facts do not give, such as "internal tooling", "initial import", "used by a data team" or a reason for the repository being private. Keep public or private out of the DESCRIPTION: that belongs in ORIGIN, and a product that is public (a website) can sit in a private repository. Do not invent company names. When you give a size, use only the file, line, commit and contributor figures listed above, exactly or rounded; never use another total.`)
	return sb.String()
}

// RunMetadata asks the AI one question built from names and counts. It returns the
// exact text that was sent, so the seller can see it.
func (a *AIRunner) RunMetadata(ctx context.Context, r *Report) string {
	a.usage.Mode = "names and counts only"
	prompt := metadataPrompt(r)
	key := sha256.Sum256([]byte(prompt))
	text := a.ask(ctx, "meta", hex.EncodeToString(key[:]), prompt, 1500)
	a.cache.save()
	applyMetadataAnswer(r, text)
	return prompt
}

// applyMetadataAnswer puts a DESCRIPTION / SUBPROJECTS / AI USE / DOMAIN / COMPONENTS
// answer into the report. Older answers with only DESCRIPTION, DOMAIN and COMPONENTS still work.
func applyMetadataAnswer(r *Report, text string) bool {
	m := parseMetaAnswer(text)
	if m.Desc == "" {
		return false
	}
	r.samplePicks = m.Sample
	var ov strings.Builder
	ov.WriteString("#### Purpose\n- " + m.Desc + "\n")
	if m.Origin != "" {
		ov.WriteString("#### Origin\n- " + m.Origin + "\n")
	}
	if len(m.Subs) > 0 {
		ov.WriteString("#### Parts and linked repositories\n")
		for _, c := range m.Subs {
			ov.WriteString("- " + c + "\n")
		}
	}
	if m.AIUse != "" {
		ov.WriteString("#### Use of AI\n- " + m.AIUse + "\n")
	}
	if m.Built != "" {
		ov.WriteString("#### How it was built\n- " + m.Built + "\n")
	}
	if len(m.Comps) > 0 {
		ov.WriteString("#### Main components\n")
		for _, c := range m.Comps {
			ov.WriteString("- " + c + "\n")
		}
	}
	r.Overview = strings.TrimSpace(ov.String())
	r.AIDomainTags = m.Tags
	return true
}

type metaAnswer struct {
	Desc, Tags, AIUse, Origin, Built string
	Sample                             []string
	Subs, Comps       []string
}

func parseMetadataAnswer(s string) (desc, tags string, comps []string) {
	m := parseMetaAnswer(s)
	return m.Desc, m.Tags, m.Comps
}

// parseMetaAnswer reads the labelled lines of an answer. A line that wraps onto the
// next line is joined to the field it belongs to.
func parseMetaAnswer(s string) metaAnswer {
	var m metaAnswer
	cur := ""
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		up := strings.ToUpper(line)
		field := func(label string) string { return strings.TrimSpace(line[len(label):]) }
		switch {
		case strings.HasPrefix(up, "DESCRIPTION:"):
			m.Desc, cur = field("DESCRIPTION:"), "desc"
		case strings.HasPrefix(up, "ORIGIN:"):
			m.Origin, cur = field("ORIGIN:"), "origin"
		case strings.HasPrefix(up, "BUILT WITH AI:"):
			m.Built, cur = field("BUILT WITH AI:"), "built"
		case strings.HasPrefix(up, "SUBPROJECTS:"):
			cur = "subs"
			m.Subs = append(m.Subs, splitSubs(field("SUBPROJECTS:"))...)
		case strings.HasPrefix(up, "AI USE:"):
			m.AIUse, cur = field("AI USE:"), "ai"
		case strings.HasPrefix(up, "DOMAIN:"):
			m.Tags, cur = field("DOMAIN:"), "tags"
		case strings.HasPrefix(up, "SAMPLE:"):
			cur = "sample"
			if v := field("SAMPLE:"); v != "" {
				m.Sample = append(m.Sample, v)
			}
		case cur == "sample" && strings.HasPrefix(line, "- "):
			m.Sample = append(m.Sample, strings.TrimSpace(line[2:]))
		case strings.HasPrefix(up, "COMPONENTS:"):
			cur = "comps"
		case cur == "comps" && strings.HasPrefix(line, "- "):
			m.Comps = append(m.Comps, strings.TrimSpace(line[2:]))
		case cur == "subs" && strings.HasPrefix(line, "- "):
			m.Subs = append(m.Subs, splitSubs(strings.TrimSpace(line[2:]))...)
		case line == "":
		case cur == "desc":
			m.Desc += " " + line
		case cur == "ai":
			m.AIUse += " " + line
		case cur == "origin":
			m.Origin += " " + line
		case cur == "built":
			m.Built += " " + line
		case cur == "subs":
			m.Subs = append(m.Subs, splitSubs(line)...)
		case cur == "sample":
			m.Sample = append(m.Sample, line)
		}
	}
	return m
}

// splitSubs splits a SUBPROJECTS value on semicolons; "none" means there are none.
func splitSubs(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ";") {
		p = strings.TrimSpace(p)
		if p == "" || strings.EqualFold(strings.Trim(p, ". "), "none") {
			continue
		}
		out = append(out, p)
	}
	return out
}
