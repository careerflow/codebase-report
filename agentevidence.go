package main

import (
	"strconv"
	"regexp"
	"sort"
	"strings"
)

// A coding agent usually leaves a trailer in the commit message, for example
// "Co-Authored-By: Claude" or "Generated with Claude Code". These patterns are checked
// against each commit message. Only the tool name and a count are kept: the message
// text, author names and emails never leave this function.
var agentTools = []struct {
	name string
	re   *regexp.Regexp
}{
	{"Claude", regexp.MustCompile(`(?i)co-authored-by:[^\n]*claude|generated with \[?claude|noreply@anthropic\.com`)},
	{"GitHub Copilot", regexp.MustCompile(`(?i)co-authored-by:[^\n]*copilot|copilot-swe-agent|copilot@github\.com`)},
	{"Cursor", regexp.MustCompile(`(?i)co-authored-by:[^\n]*cursor|cursoragent@|cursor agent`)},
	{"OpenAI Codex", regexp.MustCompile(`(?i)co-authored-by:[^\n]*(codex|chatgpt)|generated with \[?codex`)},
	{"Gemini", regexp.MustCompile(`(?i)co-authored-by:[^\n]*gemini|generated with \[?gemini`)},
	{"Devin", regexp.MustCompile(`(?i)devin-ai-integration|co-authored-by:[^\n]*devin`)},
	{"Aider", regexp.MustCompile(`(?i)^aider(\(|:)|\(aider\)|co-authored-by:[^\n]*aider`)},
}

var automationAuthor = regexp.MustCompile(`(?i)\[bot\]|^github-actions|^dependabot|^renovate|^semantic-release`)

// readAgentEvidence counts commits that carry a coding-agent trailer, per tool, and
// commits made by automation accounts (dependency and release bots), which are not AI.
func readAgentEvidence(git func(args ...string) (string, error), gs *GitStats) {
	out, err := git("log", "--no-color", "--format=%x1e%an%x1f%B")
	if err != nil {
		return
	}
	perTool := map[string]int{}
	for _, rec := range strings.Split(out, "\x1e") {
		if strings.TrimSpace(rec) == "" {
			continue
		}
		author, body, _ := strings.Cut(rec, "\x1f")
		hit := false
		for _, t := range agentTools {
			if t.re.MatchString(body) {
				perTool[t.name]++
				hit = true
			}
		}
		if hit {
			gs.AgentCommits++
		}
		if automationAuthor.MatchString(strings.TrimSpace(author)) {
			gs.AutomationCommits++
		}
	}
	for n, c := range perTool {
		gs.AgentTools = append(gs.AgentTools, NamedCount{Name: n, Count: c})
	}
	sort.Slice(gs.AgentTools, func(i, j int) bool {
		if gs.AgentTools[i].Count != gs.AgentTools[j].Count {
			return gs.AgentTools[i].Count > gs.AgentTools[j].Count
		}
		return gs.AgentTools[i].Name < gs.AgentTools[j].Name
	})
}

// agentShare is the percentage of commits with an agent trailer, one decimal place.
func (g *GitStats) agentShare() float64 {
	if g == nil || g.Commits == 0 {
		return 0
	}
	return float64(g.AgentCommits) * 1000 / float64(g.Commits) / 10
}

// agentLine is one plain sentence for the report, the manifest notes and the AI facts.
func (g *GitStats) agentLine() string {
	if g == nil || g.Commits == 0 {
		return ""
	}
	if g.AgentCommits == 0 {
		return "no commit carries a coding-agent trailer"
	}
	var tools []string
	for _, t := range g.AgentTools {
		tools = append(tools, t.Name)
	}
	return strings.TrimSpace(strings.Join([]string{
		itoa(g.AgentCommits), "of", itoa(g.Commits), "commits (" + trimFloat(g.agentShare()) + "%) carry a coding-agent trailer from",
		strings.Join(tools, ", ")}, " "))
}

func trimFloat(f float64) string {
	s := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(f, 'f', 1, 64), "0"), ".")
	if s == "" {
		return "0"
	}
	return s
}
