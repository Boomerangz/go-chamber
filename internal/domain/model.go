package domain

import "encoding/json"

// ModelMessage is model context, distinct from the presentation-oriented Item.
type ModelMessage struct {
	Images    []ModelImage
	Role      string
	Text      string
	Reasoning string
	ToolCalls []ModelToolCall
	CallID    string
	Replay    ModelReplay
	Summary   bool `json:"Summary,omitempty"`
	// Cleared marks a tool result whose output was dropped from the context;
	// the call stays, so the model can run it again.
	Cleared bool `json:"Cleared,omitempty"`
	// Compaction is what a summary carries forward: the model's notes and,
	// taken from the tool calls rather than its words, the files and plan.
	Compaction *CompactionState `json:"Compaction,omitempty"`
}

// CompactionState is what the conversation before a summary left behind.
type CompactionState struct {
	Notes    string
	Read     []string `json:"Read,omitempty"`
	Modified []string `json:"Modified,omitempty"`
	Plan     string   `json:"Plan,omitempty"`
}

// ModelReplay is opaque provider-owned context. Only the producing adapter may
// interpret it. Source binds it to the endpoint, model and authenticated account.
type ModelReplay struct {
	Format string
	Source string
	Data   json.RawMessage `json:"Data,omitempty"`
	// Model is the Native profile that produced the replay.
	Model string `json:"Model,omitempty"`
}

type ModelToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

type ModelTool struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

type ModelRequest struct {
	Model        string
	SessionID    SessionID
	Instructions string
	Effort       string
	StepLimit    int  `json:"stepLimit,omitempty"`
	GoalActive   bool `json:"-"`
	Messages     []ModelMessage
	Tools        []ModelTool
	OutputSchema json.RawMessage
}

// ModelDelta is display-only. Tool execution must wait for a successful result.
type ModelDelta struct {
	Text      string
	Reasoning string
	Retry     *ModelUsage
}

type ModelUsage struct {
	Input       int64    `json:"input,omitempty"`
	Output      int64    `json:"output,omitempty"`
	CachedInput int64    `json:"cachedInput,omitempty"`
	Reasoning   int64    `json:"reasoning,omitempty"`
	CostUSD     *float64 `json:"costUsd,omitempty"`
}

type ModelResult struct {
	Message ModelMessage
	Usage   ModelUsage
}

// Conversation stores model context independently of UI events. Every assistant
// tool call is paired with a result before execution can cause side effects.
type Conversation struct {
	ID             string
	Model          string
	Effort         string
	StepLimit      int `json:"stepLimit,omitempty"`
	Messages       []ModelMessage
	Parent         string
	Busy           bool
	PendingPrompt  string
	PermissionMode string
	Depth          int
	LastError      string
	Usage          NativeAccounting `json:"Usage,omitzero"`
	Goal           *Goal            `json:"Goal,omitempty"`
	Todos          []TodoItem       `json:"Todos,omitempty"`
	// Title and Background describe a child: a background child reports its
	// result to the parent, which is not waiting for it.
	Title      string `json:"Title,omitempty"`
	Background bool   `json:"Background,omitempty"`
}

// ModelImage is a validated inline image owned by the conversation.
type ModelImage struct{ URL string }
