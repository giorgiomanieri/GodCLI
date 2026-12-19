package transcript

import "encoding/json"

// Provider names the agent that wrote a transcript.
type Provider string

// The providers whose transcripts can be read.
const (
	// ProviderClaude is Claude Code (~/.claude/projects/<project>/<session>.jsonl).
	ProviderClaude Provider = "claude"
	// ProviderCodex is the Codex CLI (~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl).
	ProviderCodex Provider = "codex"
)

// Kind is the kind of a normalized chat message.
type Kind string

// The message kinds a transcript produces.
const (
	// KindText is a user or assistant text turn.
	KindText Kind = "text"
	// KindToolUse is a tool call; its result, when found, is in Message.ToolResult.
	KindToolUse Kind = "tool_use"
	// KindToolResult is a tool result that names no call (a call's own result is attached to it).
	KindToolResult Kind = "tool_result"
	// KindThinking is a reasoning block.
	KindThinking Kind = "thinking"
	// KindTaskNotification is a one-line status note (Codex: "Turn interrupted").
	KindTaskNotification Kind = "task_notification"
)

// Usage holds the four token counters the API reports for one response.
type Usage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

// Compaction describes a conversation compaction recorded in a transcript.
type Compaction struct {
	// Phase is "running", "done" or "failed".
	Phase string `json:"phase"`
	// Trigger is "manual" or "auto".
	Trigger    string `json:"trigger,omitempty"`
	PreTokens  int64  `json:"preTokens,omitempty"`
	PostTokens int64  `json:"postTokens,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	Error      string `json:"error,omitempty"`
}

// Image is an image attached to a user turn: inline (MediaType and the base64 Data) or a file
// reference (Path). An inline image over MaxImageBytes keeps its type and size but no data
// (Omitted), so one pasted photo cannot make a page weigh tens of megabytes.
type Image struct {
	MediaType string `json:"mediaType,omitempty"`
	Data      string `json:"data,omitempty"`
	Path      string `json:"path,omitempty"`
	Omitted   bool   `json:"omitted,omitempty"`
	Bytes     int    `json:"bytes,omitempty"`
}

// MaxImageBytes caps the decoded size of one inline image a page carries.
const MaxImageBytes = 5 << 20

// TokenUsage is how full a session's context is (Codex token_count): used of total tokens.
type TokenUsage struct {
	Used  int64 `json:"used"`
	Total int64 `json:"total"`
}

// File is a non-image file attached to a user turn.
type File struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

// ToolResult is the result paired with a tool call.
type ToolResult struct {
	// Content is the result as text, capped at MaxToolOutputChars.
	Content string `json:"content,omitempty"`
	// IsError reports a failed call.
	IsError bool `json:"isError,omitempty"`
	// ToolUseResult is the tool's structured output (Claude), with long strings capped.
	ToolUseResult json.RawMessage `json:"toolUseResult,omitempty"`
	// Timestamp is when the result row was written.
	Timestamp string `json:"timestamp,omitempty"`
}

// Message is one chat message, mirroring the fields of CodeCLI's NormalizedMessage the UI reads.
type Message struct {
	// ID is stable across reads of the same file.
	ID string `json:"id"`
	// TranscriptAnchorID is the provider's own row id a user turn can be edited or forked from.
	TranscriptAnchorID string   `json:"transcriptAnchorId,omitempty"`
	SessionID          string   `json:"sessionId"`
	Timestamp          string   `json:"timestamp"`
	Provider           Provider `json:"provider"`
	Kind               Kind     `json:"kind"`
	// Role is "user" or "assistant" for text messages.
	Role    string `json:"role,omitempty"`
	Content string `json:"content,omitempty"`
	// Model is the model that produced an assistant message (never a "<placeholder>").
	Model string `json:"model,omitempty"`
	// ResponseUsage is left on exactly one message of each API response.
	ResponseUsage   *Usage `json:"responseUsage,omitempty"`
	ResponseUsageID string `json:"responseUsageId,omitempty"`

	CommandName          string      `json:"commandName,omitempty"`
	CommandMessage       string      `json:"commandMessage,omitempty"`
	CommandArgs          string      `json:"commandArgs,omitempty"`
	IsLocalCommand       bool        `json:"isLocalCommand,omitempty"`
	IsLocalCommandStdout bool        `json:"isLocalCommandStdout,omitempty"`
	IsCompactSummary     bool        `json:"isCompactSummary,omitempty"`
	Compact              *Compaction `json:"compact,omitempty"`

	Images []Image `json:"images,omitempty"`
	Files  []File  `json:"files,omitempty"`

	// ToolName, ToolInput and ToolID describe a tool call. ToolInput is the call's input as the
	// provider wrote it (an object for Claude, a JSON-encoded string for Codex, as in CodeCLI).
	ToolName   string          `json:"toolName,omitempty"`
	ToolInput  json.RawMessage `json:"toolInput,omitempty"`
	ToolID     string          `json:"toolId,omitempty"`
	ToolResult *ToolResult     `json:"toolResult,omitempty"`
	// AgentID names the Claude subagent a Task/Agent call started (its subagents/agent-<id>.jsonl).
	AgentID string `json:"agentId,omitempty"`
	// IsError is set on standalone tool results.
	IsError bool `json:"isError,omitempty"`

	// MemoryCitations lists the memory files a Codex reply drew on.
	MemoryCitations []MemoryCitation `json:"memoryCitations,omitempty"`

	// Summary and Status carry a KindTaskNotification's text and level.
	Summary string `json:"summary,omitempty"`
	Status  string `json:"status,omitempty"`
}

// MaxToolOutputChars caps the text of one tool result and every string inside a structured
// result, as CodeCLI does (a Read of a screenshot would otherwise cost megabytes).
const MaxToolOutputChars = 40000

// Page is one slice of a conversation, oldest message first.
type Page struct {
	Messages []Message `json:"messages"`
	// Total is the number of messages in the whole conversation.
	Total int `json:"total"`
	// HasMore reports older messages before this page.
	HasMore bool `json:"hasMore"`
	Offset  int  `json:"offset"`
	// Limit is the requested page size, or -1 for "everything".
	Limit int `json:"limit"`
	// TokenUsage is the session's latest context usage, when the transcript records it (Codex).
	TokenUsage *TokenUsage `json:"tokenUsage,omitempty"`
	// Context is how many tokens fill the context window after the newest response; nil when unknown.
	Context *TokenUsage `json:"context,omitempty"`
	// Cache is when the newest response was made and how long its prompt cache lives (Claude).
	Cache *CacheInfo `json:"cache,omitempty"`
}

// Meta is what the head and the tail of a transcript say about its session.
type Meta struct {
	Provider       Provider `json:"provider"`
	SessionID      string   `json:"sessionId"`
	Cwd            string   `json:"cwd"`
	Title          string   `json:"title"`
	FirstTimestamp string   `json:"firstTimestamp"`
	LastTimestamp  string   `json:"lastTimestamp"`
	Model          string   `json:"model"`
	GitBranch      string   `json:"gitBranch,omitempty"`
	// Subagent reports a Codex sub-agent rollout, which is not a session of its own.
	Subagent bool `json:"subagent,omitempty"`
}
