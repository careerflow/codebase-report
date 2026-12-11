package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Provider is one cloud AI API. Adding a provider means adding one type here.
type Provider interface {
	Name() string
	Model() string
	Complete(ctx context.Context, system, prompt string, maxTokens int) (text string, in, out int, err error)
}

var defaultModels = map[string]string{
	"anthropic": "claude-haiku-4-5",
	"openai":    "gpt-5-mini",
	"gemini":    "gemini-2.5-flash",
}

var keyEnv = map[string]string{
	"anthropic": "ANTHROPIC_API_KEY",
	"openai":    "OPENAI_API_KEY",
	"gemini":    "GEMINI_API_KEY",
}

func NewProvider(name, model string) (Provider, error) {
	name = strings.ToLower(name)
	env, ok := keyEnv[name]
	if !ok {
		return nil, fmt.Errorf("unknown --llm %q: use anthropic, openai or gemini", name)
	}
	key := os.Getenv(env)
	if key == "" {
		key = keyFromDotEnv(env)
	}
	if key == "" {
		return nil, fmt.Errorf("put %s=your-key in a file named .env next to the program to use --llm %s", env, name)
	}
	if model == "" {
		model = defaultModels[name]
	}
	h := httpBase{key: key, model: model, client: &http.Client{Timeout: 3 * time.Minute}}
	switch name {
	case "anthropic":
		return &anthropic{h}, nil
	case "openai":
		return &openAI{h}, nil
	default:
		return &gemini{h}, nil
	}
}

type httpBase struct {
	key, model string
	client     *http.Client
}

func (h httpBase) Model() string { return h.model }

// base lets tests point the tool at a local mock server.
func base(def string) string {
	if b := os.Getenv("CODEBASE_REPORT_API_BASE"); b != "" {
		return strings.TrimSuffix(b, "/")
	}
	return def
}

// retryBase is the first back-off step; tests make it tiny.
var retryBase = 2 * time.Second

// post sends JSON with retries on rate limits and server errors.
func (h httpBase) post(ctx context.Context, url string, headers map[string]string, body any, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	var lastErr error
	var retryAfter time.Duration
	for attempt := 0; attempt < 6; attempt++ {
		if attempt > 0 {
			// Rate limits (free tiers allow only a few requests a minute) need real
			// waiting: honour Retry-After, else back off 4s, 8s, 16s, 32s, 60s.
			wait := min(retryBase<<attempt, 60*time.Second)
			if retryAfter > wait {
				wait = retryAfter
			}
			select {
			case <-time.After(min(wait, 90*time.Second)):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := h.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(data), 200))
			retryAfter = 0
			if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
				retryAfter = time.Duration(s) * time.Second
			}
			continue
		}
		if resp.StatusCode >= 300 {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(data), 300))
		}
		return json.Unmarshal(data, out)
	}
	return lastErr
}

type anthropic struct{ httpBase }

func (a *anthropic) Name() string { return "Anthropic" }

func (a *anthropic) Complete(ctx context.Context, system, prompt string, maxTokens int) (string, int, int, error) {
	var resp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			In  int `json:"input_tokens"`
			Out int `json:"output_tokens"`
		} `json:"usage"`
	}
	body := map[string]any{
		"model": a.model, "max_tokens": maxTokens, "system": system,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	}
	err := a.post(ctx, base("https://api.anthropic.com")+"/v1/messages",
		map[string]string{"x-api-key": a.key, "anthropic-version": "2023-06-01"}, body, &resp)
	if err != nil {
		return "", 0, 0, err
	}
	var sb strings.Builder
	for _, c := range resp.Content {
		if c.Type == "text" {
			sb.WriteString(c.Text)
		}
	}
	return sb.String(), resp.Usage.In, resp.Usage.Out, nil
}

type openAI struct{ httpBase }

func (o *openAI) Name() string { return "OpenAI" }

func (o *openAI) Complete(ctx context.Context, system, prompt string, maxTokens int) (string, int, int, error) {
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			In  int `json:"prompt_tokens"`
			Out int `json:"completion_tokens"`
		} `json:"usage"`
	}
	body := map[string]any{
		"model": o.model,
		// Reasoning models spend part of this budget thinking, so allow headroom.
		"max_completion_tokens": maxTokens * 4,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": prompt},
		},
	}
	if strings.HasPrefix(o.model, "gpt-5") || strings.HasPrefix(o.model, "o") {
		body["reasoning_effort"] = "low" // summaries do not need long thinking
	}
	err := o.post(ctx, base("https://api.openai.com")+"/v1/chat/completions",
		map[string]string{"Authorization": "Bearer " + o.key}, body, &resp)
	if err != nil {
		return "", 0, 0, err
	}
	if len(resp.Choices) == 0 {
		return "", resp.Usage.In, resp.Usage.Out, fmt.Errorf("empty response")
	}
	return resp.Choices[0].Message.Content, resp.Usage.In, resp.Usage.Out, nil
}

type gemini struct{ httpBase }

func (g *gemini) Name() string { return "Google Gemini" }

func (g *gemini) Complete(ctx context.Context, system, prompt string, maxTokens int) (string, int, int, error) {
	var resp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		Usage struct {
			In  int `json:"promptTokenCount"`
			Out int `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	body := map[string]any{
		"systemInstruction": map[string]any{"parts": []map[string]string{{"text": system}}},
		"contents":          []map[string]any{{"role": "user", "parts": []map[string]string{{"text": prompt}}}},
		"generationConfig":  map[string]any{"maxOutputTokens": maxTokens * 4},
	}
	if strings.Contains(g.model, "2.5-flash") {
		body["generationConfig"].(map[string]any)["thinkingConfig"] = map[string]any{"thinkingBudget": 0}
	}
	url := base("https://generativelanguage.googleapis.com") + "/v1beta/models/" + g.model + ":generateContent"
	if err := g.post(ctx, url, map[string]string{"x-goog-api-key": g.key}, body, &resp); err != nil {
		return "", 0, 0, err
	}
	var sb strings.Builder
	for _, c := range resp.Candidates {
		for _, p := range c.Content.Parts {
			sb.WriteString(p.Text)
		}
		break
	}
	return sb.String(), resp.Usage.In, resp.Usage.Out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
