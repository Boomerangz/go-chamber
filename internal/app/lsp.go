package app

import "context"

type LspOperation string

const (
	LspGoToDefinition     LspOperation = "goToDefinition"
	LspFindReferences     LspOperation = "findReferences"
	LspGoToImplementation LspOperation = "goToImplementation"
	LspHover              LspOperation = "hover"
)

const (
	LspErrInvalidArgs          = "LSP_INVALID_ARGS"
	LspErrWorkspaceRequired    = "LSP_WORKSPACE_REQUIRED"
	LspErrFileOutsideWorkspace = "LSP_FILE_OUTSIDE_WORKSPACE"
	LspErrUnavailable          = "LSP_UNAVAILABLE"
	LspErrUnsupportedOperation = "LSP_UNSUPPORTED_OPERATION"
	LspErrUnsupportedEncoding  = "LSP_UNSUPPORTED_ENCODING"
	LspErrSpawnFailed          = "LSP_SPAWN_FAILED"
	LspErrServerExited         = "LSP_SERVER_EXITED"
	LspErrProtocolError        = "LSP_PROTOCOL_ERROR"
	LspErrMessageTooLarge      = "LSP_MESSAGE_TOO_LARGE"
	LspErrMalformedResponse    = "LSP_MALFORMED_RESPONSE"
	LspErrServerError          = "LSP_SERVER_ERROR"
	LspErrTimeout              = "LSP_TIMEOUT"
)

// LspPosition is zero-based with UTF-16 code unit character offsets.
type LspPosition struct {
	Line      int
	Character int
}

type LspRange struct {
	Start LspPosition
	End   LspPosition
}

type LspLocation struct {
	URI   string
	Range LspRange
}

type LspHoverResult struct {
	Contents string
	Range    *LspRange
}

type LspQuery struct {
	Operation     LspOperation
	FilePath      string
	Position      LspPosition
	WorkspaceRoot string
}

type LspResultKind string

const (
	LspResultLocations LspResultKind = "locations"
	LspResultHover     LspResultKind = "hover"
)

type LspResult struct {
	Kind         LspResultKind
	Locations    []LspLocation
	Hover        *LspHoverResult
	WorkspaceURI string
}

type LspService interface {
	Query(ctx context.Context, query LspQuery) (LspResult, error)
}

type LspError struct {
	Code    string
	Message string
}

func (e *LspError) Error() string { return "[" + e.Code + "] " + e.Message }
