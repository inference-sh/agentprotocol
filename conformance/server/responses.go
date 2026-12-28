package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

func newResponse(id, status string, output []ResponseItem, usage *Usage) ResponseObject {
	ts := time.Now().Unix()
	if output == nil {
		output = []ResponseItem{} // clients (grok) reject "output": null
	}
	if usage != nil && usage.InputTokensDetails == nil {
		usage.InputTokensDetails = &TokenDetails{}
		usage.OutputTokensDetails = &TokenDetails{}
	}
	return ResponseObject{
		ID: id, Object: "response", Ts: ts, TsAlt: ts, Model: "mock-model",
		Status: status, Output: output, Usage: usage,
	}
}

func (s *MockServer) handleResponses(w http.ResponseWriter, r *http.Request) {
	req, body, idx := s.parseRequest(r)
	if req.Stream {
		s.markStreamed(idx)
	}

	// Side calls that ask for one specific function (grok's session_title)
	// get that function call, the way the real backend answers them.
	if name := req.singleFunction(); name != "" && name != s.currentToolName() {
		s.responsesFunctionCall(w, name, `{"`+name+`":"Mock value"}`)
		return
	}

	if s.shouldToolCall(req.hasTools() && s.bodyOffersTool(body), r.URL.Path) {
		s.markToolCall(idx)
		name, args := s.getToolCall()
		ns := s.toolCallNamespace()
		if ns == "" {
			ns = responsesNamespaceOf(body, name)
		}
		if calls := s.takeParallel(); len(calls) > 0 {
			s.responsesParallel(w, ns, name, calls)
			return
		}
		s.responsesFunctionCallIn(w, ns, name, args)
		return
	}

	s.responsesText(w, s.getResponse())
}

func (s *MockServer) currentToolName() string {
	name, _ := s.getToolCall()
	return name
}

func (s *MockServer) responsesText(w http.ResponseWriter, text string) {
	part := ResponsePart{Type: "output_text", Text: text, Annotations: []any{}}
	msg := ResponseItem{Type: "message", ID: "msg_mock_1", Status: "completed", Role: "assistant", Content: []ResponsePart{part}}
	emptyPart := ResponsePart{Type: "output_text", Annotations: []any{}}
	emptyMsg := ResponseItem{Type: "message", ID: "msg_mock_1", Status: "in_progress", Role: "assistant", Content: []ResponsePart{emptyPart}}

	events := []sseEvent{
		typed("response.created", map[string]any{
			"response": newResponse("mock-resp-1", "in_progress", nil, nil),
		}),
		typed("response.output_item.added", map[string]any{
			"output_index": 0, "item": emptyMsg,
		}),
		typed("response.content_part.added", map[string]any{
			"item_id": "msg_mock_1", "output_index": 0, "content_index": 0, "part": emptyPart,
		}),
		typed("response.output_text.delta", map[string]any{
			"item_id": "msg_mock_1", "output_index": 0, "content_index": 0, "delta": text,
		}),
		typed("response.output_text.done", map[string]any{
			"item_id": "msg_mock_1", "output_index": 0, "content_index": 0, "text": text,
		}),
		typed("response.content_part.done", map[string]any{
			"item_id": "msg_mock_1", "output_index": 0, "content_index": 0, "part": part,
		}),
		typed("response.output_item.done", map[string]any{
			"item_id": "msg_mock_1", "output_index": 0, "item": msg,
		}),
		typed("response.completed", map[string]any{
			"response": newResponse("mock-resp-1", "completed", []ResponseItem{msg},
				&Usage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15}),
		}),
	}
	streamSSEEvents(w, events)
}

func (s *MockServer) responsesFunctionCall(w http.ResponseWriter, name, args string) {
	s.responsesFunctionCallIn(w, "", name, args)
}

func (s *MockServer) responsesFunctionCallIn(w http.ResponseWriter, namespace, name, args string) {
	empty := ""
	n := s.toolCallN()
	fcID, callID := fmt.Sprintf("fc_mock_%d", n), fmt.Sprintf("call_mock_%d", n)
	fc := ResponseItem{
		Type: "function_call", ID: fcID, CallID: callID,
		Name: name, Namespace: namespace, Arguments: &empty, Status: "in_progress",
	}
	fcDone := ResponseItem{
		Type: "function_call", ID: fcID, CallID: callID,
		Name: name, Namespace: namespace, Arguments: &args, Status: "completed",
	}

	events := []sseEvent{
		typed("response.created", map[string]any{
			"response": newResponse("mock-resp-tc", "in_progress", nil, nil),
		}),
		typed("response.output_item.added", map[string]any{
			"response_id": "mock-resp-tc", "output_index": 0, "item": fc,
		}),
		typed("response.function_call_arguments.delta", map[string]any{
			"response_id": "mock-resp-tc", "item_id": fcID, "output_index": 0, "delta": args,
		}),
		typed("response.function_call_arguments.done", map[string]any{
			"response_id": "mock-resp-tc", "item_id": fcID, "output_index": 0, "arguments": args,
		}),
		typed("response.output_item.done", map[string]any{
			"response_id": "mock-resp-tc", "output_index": 0, "item": fcDone,
		}),
		typed("response.completed", map[string]any{
			"response": newResponse("mock-resp-tc", "completed", []ResponseItem{fcDone},
				&Usage{InputTokens: 10, OutputTokens: 12, TotalTokens: 22}),
		}),
	}
	streamSSEEvents(w, events)
}

// responsesNamespaces maps each Responses namespace a request declares to
// the tools inside it. A namespace is a container the model calls into
// ({"namespace":ns,"name":tool}), not a tool of its own.
func responsesNamespaces(body []byte) map[string][]string {
	var req struct {
		Tools []struct {
			Type  string `json:"type"`
			Name  string `json:"name"`
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"tools"`
	}
	if json.Unmarshal(body, &req) != nil {
		return nil
	}
	out := map[string][]string{}
	for _, t := range req.Tools {
		if t.Type != "namespace" {
			continue
		}
		for _, inner := range t.Tools {
			out[t.Name] = append(out[t.Name], inner.Name)
		}
	}
	return out
}

// responsesNamespaceOf is the namespace a request declares the tool in, or
// "" when it declares it flat (or not at all): the model calls a tool in a
// namespace with that namespace, as codex declares MCP tools.
func responsesNamespaceOf(body []byte, tool string) string {
	for ns, tools := range responsesNamespaces(body) {
		for _, t := range tools {
			if t == tool {
				return ns
			}
		}
	}
	return ""
}
