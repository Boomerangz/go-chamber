package extensions

import (
	"context"
	"errors"
	"time"
)

var (
	ErrInvalidSkill  = errors.New("invalid skill")
	ErrSkillNotFound = errors.New("skill not found")
)

// Skill describes a discovered SKILL.md entry for Native sessions and UI inspection.
type Skill struct {
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	Path            string `json:"path"`
	Dir             string `json:"dir"`
	Scope           string `json:"scope"`  // project | user
	Source          string `json:"source"` // agents | claude | codex
	BodySize        int    `json:"bodySize"`
	Enabled         bool   `json:"enabled"`
	PersonalEnabled *bool  `json:"personalEnabled,omitempty"`
	ProjectOverride *bool  `json:"projectOverride,omitempty"`
	Editable        bool   `json:"editable"`
}

// SkillDetail includes the full SKILL.md contents and parsed body for editing.
type SkillDetail struct {
	Skill   Skill  `json:"skill"`
	Content string `json:"content"`
	Body    string `json:"body"`
}

// SkillWriteInput describes a user/project SKILL.md create or update operation.
type SkillWriteInput struct {
	Scope       string `json:"scope"` // project | user
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
}

// SkillCatalog lists available skills for a workspace directory.
type SkillCatalog interface {
	ListSkills(ctx context.Context, cwd string) ([]Skill, error)
}

// SkillManager extends SkillCatalog with SKILL.md CRUD and personal enable/disable toggles.
type SkillManager interface {
	SkillCatalog
	GetSkill(ctx context.Context, cwd, name string) (SkillDetail, error)
	SaveSkill(ctx context.Context, cwd string, in SkillWriteInput) (SkillDetail, error)
	DeleteSkill(ctx context.Context, cwd, scope, name string) error
	SetSkillEnabled(ctx context.Context, name string, enabled bool) error
}

// SkillPrefRepo stores personal enabled/disabled overrides for Native skills.
type SkillPrefRepo interface {
	DisabledSkills(ctx context.Context) (map[string]bool, error)
	SetSkillDisabled(ctx context.Context, name string, disabled bool) error
}

// ScopedSkillPrefRepo optionally extends SkillPrefRepo with project-level
// enabled/disabled overrides. A nil value removes the project override.
type ScopedSkillPrefRepo interface {
	SkillPrefRepo
	ProjectSkillPrefs(ctx context.Context, project string) (map[string]bool, error)
	SetProjectSkillPref(ctx context.Context, project, name string, enabled *bool) error
}

// ProjectSkillManager optionally extends SkillManager with project-scoped
// enable/disable overrides and session-scoped effective skill queries.
type ProjectSkillManager interface {
	SkillManager
	SetProjectSkillEnabled(ctx context.Context, project, name string, enabled *bool) error
	ListSkillsForProject(ctx context.Context, cwd, project string) ([]Skill, error)
}

// MCPOAuthToken stores an OAuth 2.0 token set for a remote HTTP MCP server.
// Tokens are excluded from session exports and API responses.
type MCPOAuthToken struct {
	ServerKey     string
	ServerURL     string
	ClientID      string
	TokenEndpoint string
	AccessToken   string
	RefreshToken  string
	TokenType     string
	Scope         string
	ExpiresAt     time.Time
	UpdatedAt     time.Time
}

// MCPOAuthTokenRepo persists OAuth tokens for Native remote HTTP MCP servers.
type MCPOAuthTokenRepo interface {
	GetMCPOAuthToken(ctx context.Context, serverKey string) (*MCPOAuthToken, error)
	SaveMCPOAuthToken(ctx context.Context, token MCPOAuthToken) error
	DeleteMCPOAuthToken(ctx context.Context, serverKey string) error
	ListMCPOAuthKeys(ctx context.Context) (map[string]bool, error)
}
