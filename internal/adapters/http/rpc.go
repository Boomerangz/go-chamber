package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/igorzygin/dsx/internal/adapters/jsonrpc"
	"github.com/igorzygin/dsx/internal/adapters/sdk"
)

const maxRPCHTTPBodyBytes = 1 << 20 // 1 MiB

// NewRPCHandler serves stateless JSON-RPC 2.0 SDK requests over POST /api/rpc.
func NewRPCHandler(srv *sdk.Server) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxRPCHTTPBodyBytes)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, "request body exceeds 1 MiB limit", http.StatusRequestEntityTooLarge)
				return
			}
			writeJSON(w, http.StatusBadRequest, jsonrpc.Response{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   jsonrpc.NewError(jsonrpc.CodeParseError, "failed to read request body", nil),
			})
			return
		}

		trimmed := bytes.TrimSpace(body)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			writeJSON(w, http.StatusBadRequest, jsonrpc.Response{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   jsonrpc.NewError(jsonrpc.CodeInvalidRequest, "expected JSON-RPC 2.0 request object", nil),
			})
			return
		}

		var req jsonrpc.Request
		if err := json.Unmarshal(trimmed, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, jsonrpc.Response{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   jsonrpc.NewError(jsonrpc.CodeParseError, "invalid JSON", nil),
			})
			return
		}
		if req.JSONRPC != "2.0" || req.Method == "" || len(bytes.TrimSpace(req.ID)) == 0 {
			id := req.ID
			if len(bytes.TrimSpace(id)) == 0 {
				id = json.RawMessage("null")
			}
			writeJSON(w, http.StatusBadRequest, jsonrpc.Response{
				JSONRPC: "2.0",
				ID:      id,
				Error:   jsonrpc.NewError(jsonrpc.CodeInvalidRequest, "invalid JSON-RPC 2.0 request", nil),
			})
			return
		}

		res, herr := srv.Handle(r.Context(), req)
		if herr != nil {
			var rpcErr *jsonrpc.Error
			if !errors.As(herr, &rpcErr) {
				log.Printf("http rpc internal error: %v", herr)
				rpcErr = jsonrpc.NewError(jsonrpc.CodeInternalError, "internal error", nil)
			}
			writeJSON(w, http.StatusOK, jsonrpc.Response{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   rpcErr,
			})
			return
		}
		writeJSON(w, http.StatusOK, jsonrpc.Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		})
	})
}
