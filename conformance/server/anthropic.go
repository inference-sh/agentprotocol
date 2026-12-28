package server

import (
	"encoding/json"
	"net/http"
)

func (s *MockServer) handleMessages(w http.ResponseWriter, r *http.Request) {
	req, body, idx := s.parseRequest(r)
	model := req.modelOrDefault()

	if s.shouldToolCall(req.hasTools() && s.bodyOffersTool(body), r.URL.Path) {
		s.markToolCall(idx)
		if req.Stream {
			s.markStreamed(idx)
		}
		if calls := s.takeParallel(); len(calls) > 0 {
			name, _ := s.getToolCall()
			s.anthropicParallel(w, model, name, calls, req.Stream)
			return
		}
		s.anthropicToolCall(w, model, req.Stream)
		return
	}

	text := s.getResponse()
	if req.Stream {
		s.markStreamed(idx)
		streamSSEEvents(w, anthropicTextEvents(model, text))
		return
	}

	writeJSON(w, AnthropicMessage{
		ID: "mock-1", Type: "message", Role: "assistant", Model: model,
		Content:    []ContentBlock{{Type: "text", Text: text}},
		StopReason: "end_turn",
		Usage:      &AntUsage{InputTokens: 10, OutputTokens: 5},
	})
}

func (s *MockServer) anthropicToolCall(w http.ResponseWriter, model string, stream bool) {
	name, args := s.getToolCall()
	var input any
	json.Unmarshal([]byte(args), &input)

	id := s.toolCallID("toolu")
	block := ContentBlock{Type: "tool_use", ID: id, Name: name, Input: input}

	if stream {
		streamSSEEvents(w, []sseEvent{
			{"message_start", map[string]any{
				"type":    "message_start",
				"message": AnthropicMessage{ID: "mock-tc", Type: "message", Role: "assistant", Model: model, Usage: streamStartUsage()},
			}},
			{"content_block_start", map[string]any{
				"type": "content_block_start", "index": 0,
				"content_block": ContentBlock{Type: "tool_use", ID: id, Name: name},
			}},
			{"content_block_delta", map[string]any{
				"type": "content_block_delta", "index": 0,
				"delta": map[string]string{"type": "input_json_delta", "partial_json": args},
			}},
			{"content_block_stop", map[string]any{
				"type": "content_block_stop", "index": 0,
			}},
			{"message_delta", map[string]any{
				"type":  "message_delta",
				"delta": map[string]string{"stop_reason": "tool_use"},
				"usage": AntUsage{OutputTokens: 5},
			}},
			{"message_stop", map[string]any{"type": "message_stop"}},
		})
		return
	}

	writeJSON(w, AnthropicMessage{
		ID: "mock-tc", Type: "message", Role: "assistant", Model: model,
		Content:    []ContentBlock{block},
		StopReason: "tool_use",
		Usage:      &AntUsage{InputTokens: 10, OutputTokens: 5},
	})
}

func anthropicTextEvents(model, text string) []sseEvent {
	return []sseEvent{
		{"message_start", map[string]any{
			"type":    "message_start",
			"message": AnthropicMessage{ID: "mock-1", Type: "message", Role: "assistant", Model: model, Usage: streamStartUsage()},
		}},
		{"content_block_start", map[string]any{
			"type": "content_block_start", "index": 0,
			"content_block": ContentBlock{Type: "text"},
		}},
		{"content_block_delta", map[string]any{
			"type": "content_block_delta", "index": 0,
			"delta": map[string]string{"type": "text_delta", "text": text},
		}},
		{"content_block_stop", map[string]any{
			"type": "content_block_stop", "index": 0,
		}},
		{"message_delta", map[string]any{
			"type":  "message_delta",
			"delta": map[string]string{"stop_reason": "end_turn"},
			"usage": AntUsage{OutputTokens: 5},
		}},
		{"message_stop", map[string]any{"type": "message_stop"}},
	}
}

// streamStartUsage is message_start's usage as the Messages API streams it:
// the input tokens, and the output so far (1), which message_delta replaces
// with the final count. An agent reads its context fill from it.
func streamStartUsage() *AntUsage { return &AntUsage{InputTokens: 10, OutputTokens: 1} }
