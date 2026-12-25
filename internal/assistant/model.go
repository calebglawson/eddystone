// Package assistant runs reflection sessions: it assembles the prompt from the
// library and the user's history, talks to Claude, and turns tool calls into
// commitments.
package assistant

import (
	"context"
	"encoding/json"

	"eddystone/internal/database"
)

// Turn is one API message as stored: Blocks is the wire-format content array,
// replayed unchanged on later requests (thinking blocks must not be edited).
type Turn struct {
	Role   string          `json:"role"`
	Blocks json.RawMessage `json:"content"`
	// OutputConfig on a system turn sets effort from there on (per-message effort).
	OutputConfig map[string]string `json:"output_config,omitempty"`
	// ClearAt on a system turn says when the model stops seeing it (see tailTurn).
	ClearAt string `json:"clear_at,omitempty"`
}

type SystemBlock struct {
	Text string
	// Label names the block in the usage debug view.
	Label string
	// Cache marks a prompt-cache breakpoint after this block.
	Cache bool
	// LongCache keeps that breakpoint for an hour instead of 5 minutes. Only for
	// blocks that rarely change, and only before every 5-minute breakpoint.
	LongCache bool
	// Tail marks context that changes during a session (today, cards, commitments).
	// It is sent after the conversation as a system message, not in the system
	// prompt, so a change to it doesn't invalidate the cached conversation. Later
	// requests resend each one in place (see mergeTurns).
	Tail bool
}

type Request struct {
	// Kind names the call for usage logs (chat, note, memory, ...); SessionID ties it to a session.
	Kind      string
	SessionID int64
	System    []SystemBlock
	Turns     []Turn
	Tools     []Tool
	// NoToolCalls sends Tools, so the request shares the chat's cached prefix
	// (tools come first), but tells the model not to call any.
	NoToolCalls bool
	// WebSearches gives the model Anthropic's web search tool, allowing that many searches; 0 leaves it out.
	WebSearches int
	// WebAllowed limits web search to these domains (and their subdomains); WebBlocked
	// keeps it off these. The API takes one or the other, never both.
	WebAllowed, WebBlocked []string
}

// Tool is a client tool the model may call. Schema is strict-shaped (every
// property required, additionalProperties false) either way.
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
	// Strict makes the API constrain the model's input to Schema. The API compiles
	// every strict schema in a request into one grammar with a size limit, so only
	// tools whose input becomes saved user data set it; the rest validate in Run.
	Strict bool
	// Run returns the text given back to the model; an error becomes an
	// is_error result the model can correct.
	Run func(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error)
}

type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage
}

type Reply struct {
	Text       string
	Blocks     json.RawMessage
	ToolCalls  []ToolCall
	StopReason string
	// ContextTokens is the request's size: input plus cache reads and writes.
	ContextTokens int64
}

type Feeling = database.Feeling

type NoteDraft struct {
	Title           string    `json:"title"`
	SummaryMd       string    `json:"summary_md"`
	Themes          []string  `json:"themes"`
	Feelings        []Feeling `json:"feelings"`
	SkillsDiscussed []string  `json:"skills_discussed"`
}

// Model is the Claude boundary; tests substitute a fake.
type Model interface {
	// Chat streams one assistant turn, calling onText with each text delta.
	Chat(ctx context.Context, req Request, onText func(string)) (Reply, error)
	// Structured appends prompt as a user turn to req and returns JSON matching schema.
	Structured(ctx context.Context, req Request, prompt string, schema map[string]any) (json.RawMessage, error)
}

func userText(text string) Turn {
	b, _ := json.Marshal([]map[string]string{{"type": "text", "text": text}})
	return Turn{Role: "user", Blocks: b}
}

func assistantText(text string) Turn {
	b, _ := json.Marshal([]map[string]string{{"type": "text", "text": text}})
	return Turn{Role: "assistant", Blocks: b}
}

type toolResult struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error,omitempty"`
}

func toolResults(rs []toolResult) Turn {
	b, _ := json.Marshal(rs)
	return Turn{Role: "user", Blocks: b}
}
