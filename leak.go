package main

import "strings"

const leakMinLen = 20

// LeakIndex remembers every source line of 20+ characters so the report can be
// checked for verbatim copies before it is written.
type LeakIndex struct {
	byPrefix map[string][]string
	seen     map[string]bool
}

func NewLeakIndex() *LeakIndex {
	return &LeakIndex{byPrefix: map[string][]string{}, seen: map[string]bool{}}
}

func (l *LeakIndex) AddSource(data []byte) {
	for _, raw := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(raw)
		if len(t) < leakMinLen || l.seen[t] {
			continue
		}
		l.seen[t] = true
		k := t[:leakMinLen]
		l.byPrefix[k] = append(l.byPrefix[k], t)
	}
}

// Find returns the source lines that appear anywhere in text.
func (l *LeakIndex) Find(text string) []string {
	var hits []string
	found := map[string]bool{}
	for i := 0; i+leakMinLen <= len(text); i++ {
		cands, ok := l.byPrefix[text[i:i+leakMinLen]]
		if !ok {
			continue
		}
		for _, c := range cands {
			if !found[c] && strings.HasPrefix(text[i:], c) {
				found[c] = true
				hits = append(hits, c)
			}
		}
	}
	return hits
}

// Redact replaces any source line found in s.
func (l *LeakIndex) Redact(s string) (string, int) {
	hits := l.Find(s)
	for _, h := range hits {
		s = strings.ReplaceAll(s, h, "[removed: matched source code]")
	}
	return s, len(hits)
}
