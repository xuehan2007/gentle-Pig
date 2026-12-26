// SPDX-License-Identifier: MIT
//
// Protected-replay detection adapted from pi-live-compact v0.3.2
// (penro-route.js appendOnlyReason, MIT; upstream policy from Penro Loop
// v1.2.0, Apache-2.0). Changing messages that carry signed or encrypted
// reasoning breaks providers' replay checks and invalidates their KV cache;
// when one is present this plugin only offloads new tool results and leaves
// old messages alone.

package penroloop

import (
	"encoding/json"
	"regexp"
	"strings"
)

const (
	guardAuto = "auto"
	guardOn   = "on"
	guardOff  = "off"
)

var (
	responsesAPI = regexp.MustCompile(`(?i)(?:^|-)responses$`)
	gptVersion   = regexp.MustCompile(`(?i)^gpt-(\d+)(?:\.(\d+))?`)
	oSeries      = regexp.MustCompile(`(?i)^(?:o3|o4)\b`)
	plainReason  = map[string]bool{
		"reasoning_content": true,
		"reasoning":         true,
		"reasoning_text":    true,
	}
)

func nonEmptyString(v any) bool {
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) != ""
}

func presentString(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	return nonEmptyString(m[key])
}

// protectedDetails reports opaque/encrypted replay data attached to a message
// or block (reasoning_opaque, reasoning_details entries with data/signature/...).
func protectedDetails(value map[string]any) bool {
	if value == nil {
		return false
	}
	if presentString(value, "reasoning_opaque") {
		return true
	}
	for _, key := range []string{"reasoning_details", "reasoningDetails"} {
		items, ok := value[key].([]any)
		if !ok {
			continue
		}
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			for _, field := range []string{
				"data", "signature", "encrypted_content", "encryptedContent",
				"thinkingSignature", "thoughtSignature",
			} {
				if presentString(item, field) {
					return true
				}
			}
		}
	}
	return false
}

func signedThinkingSignature(value any, api string) bool {
	s, ok := value.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return false
	}
	if !strings.EqualFold(api, "openai-completions") {
		return true
	}
	trimmed := strings.TrimSpace(s)
	if plainReason[trimmed] {
		return false
	}
	if strings.HasPrefix(trimmed, "[") {
		var parsed []any
		if json.Unmarshal([]byte(trimmed), &parsed) == nil {
			if len(parsed) == 0 {
				return false
			}
			// OpenRouter reasoning_details encoded into thinkingSignature.
			return protectedDetails(map[string]any{"reasoning_details": parsed})
		}
		return true
	}
	return true
}

func signedBlock(block map[string]any, api string) bool {
	if block == nil {
		return false
	}
	kind, _ := block["type"].(string)
	if kind == "redacted_thinking" {
		return true
	}
	if presentString(block, "thoughtSignature") || protectedDetails(block) {
		return true
	}
	switch kind {
	case "thinking", "reasoning", "reasoning.encrypted":
		if redacted, ok := block["redacted"].(bool); ok && redacted {
			return true
		}
		if signedThinkingSignature(block["thinkingSignature"], api) {
			return true
		}
		for _, field := range []string{"signature", "encrypted_content", "encryptedContent", "data"} {
			if presentString(block, field) {
				return true
			}
		}
	}
	return false
}

func protectedMessage(message map[string]any) string {
	role, _ := message["role"].(string)
	if role != "assistant" {
		return ""
	}
	if protectedDetails(message) {
		return "protected-replay"
	}
	api, _ := message["api"].(string)
	blocks, _ := message["content"].([]any)
	if len(blocks) == 0 {
		return ""
	}
	google := strings.EqualFold(api, "google-generative-ai") || strings.EqualFold(api, "google-vertex")
	for _, raw := range blocks {
		block, _ := raw.(map[string]any)
		if block == nil {
			continue
		}
		if signedBlock(block, api) {
			return "protected-replay"
		}
		if google {
			if kind, _ := block["type"].(string); kind == "text" && presentString(block, "textSignature") {
				return "protected-replay"
			}
		}
	}
	// OpenAI reasoning models on the Responses API require replaying encrypted
	// reasoning items exactly; editing old messages there is never worth it.
	modelID, _ := message["model"].(string)
	if modelID != "" && responsesAPI.MatchString(api) && reasoningModel(modelID) {
		return "responses"
	}
	return ""
}

func reasoningModel(model string) bool {
	name := model
	if idx := strings.LastIndexAny(name, "/:"); idx >= 0 {
		name = name[idx+1:]
	}
	if oSeries.MatchString(name) {
		return true
	}
	if m := gptVersion.FindStringSubmatch(name); m != nil {
		major := atoi(m[1])
		minor := atoi(m[2])
		if major > 6 || (major == 6 && minor >= 2) {
			return true
		}
	}
	return false
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// AppendOnlyReason reports why rewriting old messages is unsafe for this
// message list, or "" when it is safe. mode is "auto", "on" or "off".
func AppendOnlyReason(mode string, messages []any) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", guardAuto:
	case guardOff:
		return ""
	case guardOn:
		return "forced"
	default:
	}
	for _, raw := range messages {
		message, _ := raw.(map[string]any)
		if reason := protectedMessage(message); reason != "" {
			return reason
		}
	}
	return ""
}
