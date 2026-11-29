package harness

import (
	"context"
	"encoding/json"
	"strings"
)

// TurnRunner is an engine that runs whole turns itself, tools included, such as Claude
// Code. The agent hands it each batch of messages and shows what it reports to the sink.
type TurnRunner interface {
	Name() string
	RunTurn(ctx context.Context, text string, s Sink) (final string, err error)
	Close()
}

// Sink takes what a TurnRunner reports during a turn.
type Sink interface {
	Delta(d Delta)
	ToolStart(id, name, label string)
	ToolDone(id, result string, isError bool)
	Usage(u Usage)
	// Approve asks the user whether a tool call may run.
	Approve(tool, label string) bool
}

// ccToolName shows mcp__rux__spawn_agent as spawn_agent.
func ccToolName(n string) string {
	if strings.HasPrefix(n, "mcp__") {
		if i := strings.LastIndex(n, "__"); i > 4 {
			return n[i+2:]
		}
	}
	return n
}

func ccLabel(name string, input []byte) string {
	var m map[string]any
	_ = json.Unmarshal(input, &m)
	for _, k := range []string{"command", "file_path", "pattern", "path", "url", "query", "name", "agent", "description", "prompt"} {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	if name == "TodoWrite" {
		return "update todos"
	}
	return ""
}

func toolResultText(c any) string {
	switch v := c.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, p := range v {
			if m, ok := p.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					parts = append(parts, t)
				} else if m["type"] == "image" {
					parts = append(parts, "[image]")
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func cmpStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func lastLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

type limitWriter struct {
	w interface{ WriteString(string) (int, error) }
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		l.w.WriteString(string(p[:k]))
		l.n -= k
	}
	return len(p), nil
}

// StreamParser reads Claude Code's stream-json events (stream_event, assistant and user)
// and reports them to a Sink. A live turn and a replay of stored events use the same one.
type StreamParser struct {
	// What the current message already streamed in deltas, so its complete blocks add nothing.
	sawText, sawThinking bool
}

// Event handles one event; other types are ignored.
func (p *StreamParser) Event(ev map[string]any, s Sink) {
	switch ev["type"] {
	case "stream_event":
		e, _ := ev["event"].(map[string]any)
		switch e["type"] {
		case "message_start":
			p.sawText, p.sawThinking = false, false
		case "content_block_delta":
			d, _ := e["delta"].(map[string]any)
			switch d["type"] {
			case "text_delta":
				t, _ := d["text"].(string)
				p.sawText = true
				s.Delta(Delta{Kind: "text", Text: t})
			case "thinking_delta":
				t, _ := d["thinking"].(string)
				p.sawThinking = true
				s.Delta(Delta{Kind: "thinking", Text: t})
			}
		}
	case "assistant":
		msg, _ := ev["message"].(map[string]any)
		blocks, _ := msg["content"].([]any)
		for _, b := range blocks {
			blk, _ := b.(map[string]any)
			switch blk["type"] {
			case "text":
				if !p.sawText {
					t, _ := blk["text"].(string)
					s.Delta(Delta{Kind: "text", Text: t})
				}
			case "thinking":
				if !p.sawThinking {
					t, _ := blk["thinking"].(string)
					s.Delta(Delta{Kind: "thinking", Text: t})
				}
			case "tool_use":
				id, _ := blk["id"].(string)
				name, _ := blk["name"].(string)
				input, _ := json.Marshal(blk["input"])
				s.ToolStart(id, ccToolName(name), ccLabel(name, input))
			}
		}
	case "user":
		msg, _ := ev["message"].(map[string]any)
		blocks, _ := msg["content"].([]any)
		for _, b := range blocks {
			blk, _ := b.(map[string]any)
			if blk["type"] != "tool_result" {
				continue
			}
			id, _ := blk["tool_use_id"].(string)
			isErr, _ := blk["is_error"].(bool)
			s.ToolDone(id, toolResultText(blk["content"]), isErr)
		}
	}
}
