package proxy

import "encoding/json"

// Model captures a single supported model and which endpoints will accept it.
type Model struct {
	ID                string
	OwnedBy           string
	AcceptsAnthropic  bool
	AcceptsChat       bool
	AcceptsResponses  bool
	AcceptsGoogle     bool
	AcceptsXAI        bool
	PrimaryEndpoint   string
}

// MODELS is the canonical registry. /v1/models displays it; allowlists derive from it.
var MODELS = []Model{
	// ───── Anthropic (8) ─────
	a("claude-sonnet-4-20250514"),
	a("claude-opus-4-1-20250805"),
	a("claude-sonnet-4-5-20250929"),
	a("claude-haiku-4-5-20251001"),
	a("claude-opus-4-5-20251101"),
	a("claude-sonnet-4-6"),
	a("claude-opus-4-6"),
	a("claude-opus-4-7"),

	// ───── OpenAI Chat + Responses (46 base, all also accepted on responses) ─────
	gpt("gpt-3.5-turbo"),
	gpt("gpt-4"),
	gpt("gpt-4-turbo"),
	gpt("gpt-4o"),
	gpt("gpt-4o-mini"),
	gpt("gpt-4.1"),
	gpt("gpt-4.1-mini"),
	gpt("gpt-4.1-nano"),
	gptResp("o1"),
	gptResp("o3-mini"),
	gptResp("o3"),
	gptResp("o4-mini"),
	gptResp("gpt-5"),
	gptResp("gpt-5-mini"),
	gptResp("gpt-5-nano"),
	gptResp("gpt-5.1"),
	gptResp("gpt-5.2"),
	gptResp("gpt-5.2-pro"),
	gptResp("gpt-5.4"),
	gptResp("gpt-5.4-pro"),
	gptResp("gpt-5.4-mini"),
	gptResp("gpt-5.4-nano"),
	gptResp("gpt-5.5"),
	gptResp("gpt-5.5-pro"),

	// Date snapshots
	gpt("gpt-3.5-turbo-0125"),
	gpt("gpt-4-0613"),
	gpt("gpt-4-turbo-2024-04-09"),
	gpt("gpt-4o-2024-11-20"),
	gpt("gpt-4o-mini-2024-07-18"),
	gptResp("o1-2024-12-17"),
	gptResp("o3-mini-2025-01-31"),
	gptResp("o3-2025-04-16"),
	gptResp("o4-mini-2025-04-16"),
	gpt("gpt-4.1-2025-04-14"),
	gpt("gpt-4.1-mini-2025-04-14"),
	gpt("gpt-4.1-nano-2025-04-14"),
	gptResp("gpt-5-2025-08-07"),
	gptResp("gpt-5-mini-2025-08-07"),
	gptResp("gpt-5-nano-2025-08-07"),
	gptResp("gpt-5.1-2025-11-13"),
	gptResp("gpt-5.2-2025-12-11"),
	gptResp("gpt-5.4-2026-03-05"),
	gptResp("gpt-5.4-mini-2026-03-17"),
	gptResp("gpt-5.4-nano-2026-03-17"),
	gptResp("gpt-5.5-2026-04-23"),

	// ───── OpenAI Responses-only (codex, 7) ─────
	codex("gpt-5-codex"),
	codex("gpt-5.1-codex"),
	codex("gpt-5.1-codex-mini"),
	codex("gpt-5.1-codex-max"),
	codex("gpt-5.2-codex"),
	codex("gpt-5.3-codex"),
	codex("gpt-5.3-codex-spark-preview"),

	// ───── Google Gemini (9) ─────
	g("gemini-2.0-flash-001"),
	g("gemini-2.0-flash-lite-001"),
	g("gemini-2.5-pro"),
	g("gemini-2.5-flash"),
	g("gemini-2.5-flash-lite"),
	g("gemini-3-flash-preview"),
	g("gemini-3.1-pro-preview"),
	g("gemini-3.1-flash-lite-preview"),
	g("gemini-flash-early-exp"),

	// ───── xAI (6) ─────
	x("grok-4-0709"),
	x("grok-4-fast-reasoning"),
	x("grok-code-fast-1-0825"),
	x("grok-4-1-fast-reasoning"),
	x("grok-4-1-fast-non-reasoning"),
	x("grok-4.3"),
}

// Helpers — make the table above declarative.

func a(id string) Model {
	return Model{ID: id, OwnedBy: "anthropic", AcceptsAnthropic: true, PrimaryEndpoint: "/v1/messages"}
}

// gpt: chat-tier model, accepted on both chat and responses; primary = chat.
func gpt(id string) Model {
	return Model{ID: id, OwnedBy: "openai", AcceptsChat: true, AcceptsResponses: true, PrimaryEndpoint: "/v1/chat/completions"}
}

// gptResp: GPT-5 / o-series — accepted on both chat and responses but primary = responses.
func gptResp(id string) Model {
	return Model{ID: id, OwnedBy: "openai", AcceptsChat: true, AcceptsResponses: true, PrimaryEndpoint: "/v1/responses"}
}

// codex: responses-only.
func codex(id string) Model {
	return Model{ID: id, OwnedBy: "openai", AcceptsResponses: true, PrimaryEndpoint: "/v1/responses"}
}

func g(id string) Model {
	return Model{ID: id, OwnedBy: "google", AcceptsGoogle: true, PrimaryEndpoint: "/v1beta/models/{model}:generateContent"}
}

func x(id string) Model {
	return Model{ID: id, OwnedBy: "xai", AcceptsXAI: true, PrimaryEndpoint: "/xai/v1/responses"}
}

// Allowlist sets — built once at startup.
var (
	anthropicSet map[string]struct{}
	chatSet      map[string]struct{}
	responsesSet map[string]struct{}
	googleSet    map[string]struct{}
	xaiSet       map[string]struct{}
)

func InitModels() {
	anthropicSet = map[string]struct{}{}
	chatSet = map[string]struct{}{}
	responsesSet = map[string]struct{}{}
	googleSet = map[string]struct{}{}
	xaiSet = map[string]struct{}{}

	for _, m := range MODELS {
		if m.AcceptsAnthropic {
			anthropicSet[m.ID] = struct{}{}
		}
		if m.AcceptsChat {
			chatSet[m.ID] = struct{}{}
		}
		if m.AcceptsResponses {
			responsesSet[m.ID] = struct{}{}
		}
		if m.AcceptsGoogle {
			googleSet[m.ID] = struct{}{}
		}
		if m.AcceptsXAI {
			xaiSet[m.ID] = struct{}{}
		}
	}

	Log.Info("MODELS", "Allowlist sizes — anthropic=%d chat=%d responses=%d google=%d xai=%d",
		len(anthropicSet), len(chatSet), len(responsesSet), len(googleSet), len(xaiSet))
}

func IsAnthropicAllowed(id string) bool { _, ok := anthropicSet[id]; return ok }
func IsChatAllowed(id string) bool      { _, ok := chatSet[id]; return ok }
func IsResponsesAllowed(id string) bool { _, ok := responsesSet[id]; return ok }
func IsGoogleAllowed(id string) bool    { _, ok := googleSet[id]; return ok }
func IsXAIAllowed(id string) bool       { _, ok := xaiSet[id]; return ok }

// BuildModelListJSON renders the OpenAI-compatible /v1/models response.
func BuildModelListJSON() ([]byte, error) {
	type entry struct {
		ID       string `json:"id"`
		Object   string `json:"object"`
		Created  int64  `json:"created"`
		OwnedBy  string `json:"owned_by"`
		Vendor   string `json:"vendor"`
		Endpoint string `json:"endpoint"`
	}
	created := int64(1735689600) // 2025-01-01 UTC, fixed
	out := make([]entry, 0, len(MODELS))
	for _, m := range MODELS {
		out = append(out, entry{
			ID:       m.ID,
			Object:   "model",
			Created:  created,
			OwnedBy:  m.OwnedBy,
			Vendor:   m.OwnedBy,
			Endpoint: m.PrimaryEndpoint,
		})
	}
	return json.Marshal(map[string]interface{}{
		"object": "list",
		"data":   out,
	})
}
