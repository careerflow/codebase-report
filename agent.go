package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// When the page is started by a coding agent (codebase-report ui --agent), the
// AI description needs no API key. The tool writes the same names-and-counts text it
// would have sent to an AI provider into ai-prompt.txt, the agent answers into
// ai-answer.txt, and the page applies it. The agent never sees the code folder.

const (
	agentPromptFile = "ai-prompt.txt"
	agentAnswerFile = "ai-answer.txt"
	repoMarker      = "### REPO:"
)

type agentItem struct{ Name, Prompt string }

// agentPromptText is the whole ai-prompt.txt: a short brief, then one section per repository.
func agentPromptText(dir string, items []agentItem) string {
	var sb strings.Builder
	sb.WriteString("This file holds names and counts about the codebases below (languages, folder names,\n")
	sb.WriteString("library names). It contains no source code.\n\n")
	sb.WriteString("YOUR TASK: for each section, write the answer in the format the section asks for.\n")
	sb.WriteString("Do not read any other file and do not open the person's code folder.\n")
	sb.WriteString("The one exception: when a section has a SAMPLE field, open only the files listed in the candidate list it names, to choose the sample.\n")
	sb.WriteString("Write each answer with every field its section asks for (DESCRIPTION, ORIGIN, BUILT WITH AI, SUBPROJECTS, AI USE, DOMAIN, COMPONENTS).\n")
	sb.WriteString("If a repository links to or contains other repositories that have their own section in this file,\n")
	sb.WriteString("use what you wrote for those sections to say what each of them does.\n")
	fmt.Fprintf(&sb, "Save all answers in one file: %s\n", filepath.Join(dir, agentAnswerFile))
	sb.WriteString("Start each answer with its own header line, exactly as it appears below, for example:\n\n")
	sb.WriteString(repoMarker + " name\nDESCRIPTION: ...\nORIGIN: ...\nBUILT WITH AI: ...\nSUBPROJECTS: ...\nAI USE: ...\nDOMAIN: ...\nCOMPONENTS:\n- ...\nSAMPLE: (only when the section asks for it)\n- path/to/file\n\n")
	for _, it := range items {
		sb.WriteString("==============================\n")
		sb.WriteString(repoMarker + " " + it.Name + "\n\n")
		sb.WriteString(it.Prompt + "\n\n")
	}
	return sb.String()
}

// parseAgentAnswers splits ai-answer.txt into one answer per repository name. With one
// repository, an answer without a header line is accepted as it is.
func parseAgentAnswers(text string, names []string) map[string]string {
	out := map[string]string{}
	cur := ""
	var buf, all []string
	flush := func() {
		if cur != "" {
			out[cur] = strings.TrimSpace(strings.Join(buf, "\n"))
		}
		buf = nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			continue
		}
		all = append(all, line)
		if strings.HasPrefix(strings.ToUpper(t), repoMarker) {
			flush()
			cur = ""
			want := strings.ToLower(strings.TrimSpace(t[len(repoMarker):]))
			for _, n := range names {
				if strings.ToLower(n) == want {
					cur = n
				}
			}
			continue
		}
		buf = append(buf, line)
	}
	flush()
	if len(out) == 0 && len(names) == 1 {
		out[names[0]] = strings.TrimSpace(strings.Join(all, "\n"))
	}
	for k, v := range out {
		if d, _, _ := parseMetadataAnswer(v); d == "" {
			delete(out, k)
		}
	}
	return out
}
