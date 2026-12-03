package domain

// MCPConnection contains the owner's settings for a tool server. The maps
// hold names of variables from go-chamber's environment.
type MCPConnection struct {
	Name      string            `json:"name"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	URL       string            `json:"url,omitempty"`
	HeaderEnv map[string]string `json:"headerEnv,omitempty"`
}
