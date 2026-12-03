package wire

import "github.com/igorzygin/go-chamber/internal/domain"

// Published lists every type a client receives or sends, keyed by the name
// of its golden in testdata. Client code generators start from it.
func Published() map[string]any {
	return map[string]any{
		// Responses.
		"delivery_stats":       DeliveryStats{},
		"ice_check_counters":   ICECheckCounters{},
		"rtc_diagnostic":       RTCDiagnostic{},
		"diagnostics":          Diagnostics{},
		"server_metrics":       domain.ServerMetrics{},
		"session":              domain.SessionSnapshot{},
		"event":                domain.Event{},
		"request":              domain.Request{},
		"quota":                domain.QuotaSnapshot{},
		"terminal":             domain.Terminal{},
		"health":               Health{},
		"error":                ErrorBody{},
		"image_upload":         ImageUpload{},
		"push_key":             PushKey{},
		"history_page":         HistoryPage{},
		"search_hit":           SearchHit{},
		"model_info":           ModelInfo{},
		"account_info":         AccountInfo{},
		"login_challenge":      LoginChallenge{},
		"folder_listing":       FolderListing{},
		"command":              Command{},
		"file_match":           FileMatch{},
		"external_session":     ExternalSession{},
		"cli_status":           CLIStatus{},
		"changes":              Changes{},
		"diff":                 Diff{},
		"unmerged_response":    UnmergedResponse{},
		"terminal_history":     TerminalHistoryPage{},
		"server_version_frame": ServerVersionFrame{},
		"presence_frame":       PresenceFrame{},
		"terminal_control":     TerminalControl{},
		"terminal_exit":        TerminalExit{},
		// Requests.
		"create_session":      CreateSession{},
		"send_message":        SendMessage{},
		"steer":               Steer{},
		"set_model":           SetModel{},
		"set_permission_mode": SetPermissionMode{},
		"set_reviewer":        SetApprovalReviewer{},
		"set_auto_continue":   SetAutoContinue{},
		"fork":                Fork{},
		"respond_request":     RespondRequest{},
		"import_history":      ImportHistory{},
		"create_worktree":     CreateWorktree{},
		"open_terminal":       OpenTerminal{},
		"title":               SetTitle{},
		"pin":                 SetPinned{},
		"seen":                MarkSeen{},
		"push_unsubscribe":    PushUnsubscribe{},
	}
}
