package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/base64"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// The o200k_base vocabulary (MIT licence, from OpenAI's tiktoken; sha256
// 446a9538cb6c348e3516120d7c08b09f57c36495e2acfffe59a5bf8b0cfb1a2d) is bundled
// so token counts match the buyer's tokenizer without any download.
//
//go:embed o200k_base.tiktoken.gz
var o200kGz []byte

// Same split as tiktoken's o200k_base. Go has no look-ahead, so the final
// "whitespace not followed by non-whitespace" rule is applied in splitPieces.
var o200kRe = regexp.MustCompile(`[^\r\n\p{L}\p{N}]?[\p{Lu}\p{Lt}\p{Lm}\p{Lo}\p{M}]*[\p{Ll}\p{Lm}\p{Lo}\p{M}]+(?i:'s|'t|'re|'ve|'m|'ll|'d)?` +
	`|[^\r\n\p{L}\p{N}]?[\p{Lu}\p{Lt}\p{Lm}\p{Lo}\p{M}]+[\p{Ll}\p{Lm}\p{Lo}\p{M}]*(?i:'s|'t|'re|'ve|'m|'ll|'d)?` +
	`|\p{N}{1,3}` +
	`| ?[^\s\p{L}\p{N}]+[\r\n/]*` +
	`|\s*[\r\n]+` +
	`|\s+`)

type Tokenizer struct {
	rank map[string]int
}

var (
	tokOnce sync.Once
	tok     *Tokenizer
	tokErr  error
)

// GetTokenizer loads the bundled vocabulary once (about a third of a second).
func GetTokenizer() (*Tokenizer, error) {
	tokOnce.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(o200kGz))
		if err != nil {
			tokErr = err
			return
		}
		defer zr.Close()
		t := &Tokenizer{rank: make(map[string]int, 200000)}
		sc := bufio.NewScanner(zr)
		sc.Buffer(make([]byte, 1<<16), 1<<20)
		for sc.Scan() {
			b64, id, ok := strings.Cut(sc.Text(), " ")
			if !ok {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(b64)
			n, err2 := strconv.Atoi(id)
			if err != nil || err2 != nil {
				continue
			}
			t.rank[string(raw)] = n
		}
		tokErr = sc.Err()
		tok = t
	})
	return tok, tokErr
}

// splitPieces cuts text into the pieces BPE runs on separately.
func splitPieces(s string) []string {
	var out []string
	for pos := 0; pos < len(s); {
		loc := o200kRe.FindStringIndex(s[pos:])
		if loc == nil || loc[0] != 0 || loc[1] == 0 {
			_, w := utf8.DecodeRuneInString(s[pos:])
			out = append(out, s[pos:pos+w])
			pos += w
			continue
		}
		end := pos + loc[1]
		piece := s[pos:end]
		// tiktoken: \s+(?!\S) - a run of spaces gives its last space to the next piece.
		if end < len(s) && isSpaceOnly(piece) && !strings.ContainsAny(piece, "\r\n") {
			if _, w := utf8.DecodeLastRuneInString(piece); w < len(piece) {
				end -= w
				piece = s[pos:end]
			}
		}
		out = append(out, piece)
		pos = end
	}
	return out
}

func isSpaceOnly(s string) bool {
	for _, r := range s {
		if !(r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v' || r == 0x85 || r == 0xA0 || (r >= 0x2000 && r <= 0x200a) || r == 0x2028 || r == 0x2029 || r == 0x202f || r == 0x205f || r == 0x3000 || r == 0x1680) {
			return false
		}
	}
	return s != ""
}

// pieceCount returns how many tokens one piece becomes.
func (t *Tokenizer) pieceCount(piece string) int {
	if _, ok := t.rank[piece]; ok {
		return 1
	}
	b := []byte(piece)
	if len(b) == 1 {
		return 1
	}
	parts := make([]int, len(b)+1) // start offsets of the current parts
	for i := range parts {
		parts[i] = i
	}
	for len(parts) > 2 {
		best, bi := int(^uint(0)>>1), -1
		for i := 0; i < len(parts)-2; i++ {
			if r, ok := t.rank[string(b[parts[i]:parts[i+2]])]; ok && r < best {
				best, bi = r, i
			}
		}
		if bi < 0 {
			break
		}
		parts = append(parts[:bi+1], parts[bi+2:]...)
	}
	return len(parts) - 1
}

// Count returns the number of o200k_base tokens in text.
func (t *Tokenizer) Count(text string) int {
	n := 0
	for _, p := range splitPieces(strings.ToValidUTF8(text, "\uFFFD")) {
		n += t.pieceCount(p)
	}
	return n
}
