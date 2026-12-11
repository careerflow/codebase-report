package main

import "testing"

// Token counts from OpenAI's published o200k_base examples.
func TestO200kKnownCounts(t *testing.T) {
	tk, err := GetTokenizer()
	if err != nil || len(tk.rank) < 199000 {
		t.Fatalf("vocabulary did not load: %v (%d entries)", err, len(tk.rank))
	}
	for text, want := range map[string]int{
		"tiktoken is great!": 6, // [83 8251 2488 382 2212 0]
		"hello world":        2, // [24912 2375]
		"":                   0,
		" ":                  1,
		"\n\n":               1,
	} {
		if got := tk.Count(text); got != want {
			t.Errorf("Count(%q) = %d, want %d", text, got, want)
		}
	}
}

func TestSplitKeepsEveryByte(t *testing.T) {
	text := "def f(x):\n    return x  +  1\t# ünïcode 日本語 123456\r\n\n\n  end"
	joined := ""
	for _, p := range splitPieces(text) {
		joined += p
	}
	if joined != text {
		t.Fatalf("pieces lost text: %q", joined)
	}
}
