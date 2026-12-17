package app

import "context"

// Skill describes a discovered SKILL.md entry for Native sessions and UI inspection.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path"`
	Dir         string `json:"dir"`
	Scope       string `json:"scope"`  // project | user
	Source      string `json:"source"` // agents | claude | codex
	BodySize    int    `json:"bodySize"`
}

// SkillCatalog lists available skills for a workspace directory.
type SkillCatalog interface {
	ListSkills(ctx context.Context, cwd string) ([]Skill, error)
}
