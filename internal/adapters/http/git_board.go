package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/githost"
)

func (s *server) gitBoardRoutes() {
	if s.cfg.GitBoard == nil {
		return
	}
	s.mux.HandleFunc("GET /api/issues/repositories", s.gitBoardRepositories)
	s.mux.HandleFunc("GET /api/sessions/{id}/git-reference", s.gitBoardReference)
	if s.cfg.PullRequests != nil {
		s.mux.HandleFunc("GET /api/sessions/{id}/git-reference/diff", s.gitBoardReferenceDiff)
	}
	s.mux.HandleFunc("GET /api/issues/items", s.gitBoardItems)
	s.mux.HandleFunc("GET /api/issues/labels", s.gitBoardLabels)
	s.mux.HandleFunc("GET /api/issues/items/{number}", s.gitBoardDetail)
	s.mux.HandleFunc("PATCH /api/issues/items/{number}", s.gitBoardUpdate)
	s.mux.HandleFunc("GET /api/issues/items/{number}/branches", s.gitBoardBranches)
	s.mux.HandleFunc("POST /api/issues/items/{number}/branch-update", s.gitBoardUpdateBranch)
	s.mux.HandleFunc("PATCH /api/issues/items/{number}/labels", s.gitBoardChangeLabels)
	s.mux.HandleFunc("GET /api/issues/items/{number}/people", s.gitBoardPeople)
	s.mux.HandleFunc("PATCH /api/issues/items/{number}/people", s.gitBoardChangePeople)
	s.mux.HandleFunc("POST /api/issues/items/{number}/worktree", s.gitBoardCheckout)
	s.gitBoardDiscussionRoutes()
}

func (s *server) gitBoardReference(w http.ResponseWriter, r *http.Request) {
	session, err := s.cfg.Sessions.GetSession(r.Context(), sessionID(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	item, err := s.cfg.GitBoard.Reference(r.Context(), session, r.URL.Query().Get("url"))
	s.writeGitBoard(w, item, err)
}

func (s *server) gitBoardReferenceDiff(w http.ResponseWriter, r *http.Request) {
	preview, err := s.cfg.PullRequests.ReferencePreview(r.Context(), sessionID(r), r.URL.Query().Get("url"))
	s.writeGitBoard(w, preview, err)
}

func (s *server) gitBoardUpdateBranch(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil {
		s.writeGitBoard(w, nil, githost.ErrInvalidGitBoard)
		return
	}
	var input githost.GitBoardBranchUpdate
	if !decode(w, r, &input) {
		return
	}
	values := r.URL.Query()
	if err := s.cfg.GitBoard.UpdateBranch(r.Context(), values.Get("cwd"), gitBoardRepository(values), githost.GitBoardKind(values.Get("kind")), number, input); err != nil {
		s.writeGitBoard(w, nil, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) gitBoardBranches(w http.ResponseWriter, r *http.Request) {
	number, numberErr := strconv.ParseInt(r.PathValue("number"), 10, 64)
	values := r.URL.Query()
	page, pageErr := strconv.Atoi(values.Get("page"))
	if numberErr != nil || pageErr != nil {
		s.writeGitBoard(w, nil, githost.ErrInvalidGitBoard)
		return
	}
	result, err := s.cfg.GitBoard.Branches(r.Context(), values.Get("cwd"), gitBoardRepository(values), githost.GitBoardKind(values.Get("kind")), number, page)
	s.writeGitBoard(w, result, err)
}

func (s *server) gitBoardUpdate(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil {
		s.writeGitBoard(w, nil, githost.ErrInvalidGitBoard)
		return
	}
	var change githost.GitBoardUpdate
	if !decode(w, r, &change) {
		return
	}
	values := r.URL.Query()
	item, err := s.cfg.GitBoard.Update(r.Context(), values.Get("cwd"), gitBoardRepository(values), githost.GitBoardKind(values.Get("kind")), number, change)
	s.writeGitBoard(w, item, err)
}

func (s *server) gitBoardCheckout(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Cwd string `json:"cwd"`
		githost.PullRequestCheckoutInput
	}
	if !decode(w, r, &body) {
		return
	}
	number, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil {
		s.writeGitBoard(w, nil, githost.ErrInvalidGitBoard)
		return
	}
	body.Number = number
	session, err := s.cfg.GitBoard.Checkout(r.Context(), body.Cwd, body.PullRequestCheckoutInput)
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, session)
	case errors.Is(err, app.ErrPullRequestChanged):
		writeJSON(w, http.StatusConflict, errorBody{Error: "The pull request changed. Refresh the pull request preview before checking it out.", Code: "pull_request_changed"})
	default:
		s.writeGitBoard(w, nil, err)
	}
}

func (s *server) gitBoardRepositories(w http.ResponseWriter, r *http.Request) {
	result, err := s.cfg.GitBoard.Repositories(r.Context(), r.URL.Query().Get("cwd"))
	s.writeGitBoard(w, result, err)
}

func (s *server) gitBoardItems(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	page := 1
	if raw := values.Get("page"); raw != "" {
		var err error
		if page, err = strconv.Atoi(raw); err != nil {
			s.writeGitBoard(w, nil, githost.ErrInvalidGitBoard)
			return
		}
	}
	result, err := s.cfg.GitBoard.List(r.Context(), values.Get("cwd"), githost.GitBoardQuery{
		Repository: gitBoardRepository(values), Kind: githost.GitBoardKind(values.Get("kind")), Page: page, All: values.Get("scope") == "all",
		State: values.Get("state"), Search: values.Get("q"), People: values.Get("people"), Labels: values["label"],
	})
	s.writeGitBoard(w, result, err)
}

func (s *server) gitBoardDetail(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil {
		s.writeGitBoard(w, nil, githost.ErrInvalidGitBoard)
		return
	}
	values := r.URL.Query()
	result, err := s.cfg.GitBoard.Detail(r.Context(), values.Get("cwd"), gitBoardRepository(values), githost.GitBoardKind(values.Get("kind")), number)
	s.writeGitBoard(w, result, err)
}

func gitBoardRepository(values url.Values) githost.HostedRepository {
	return githost.HostedRepository{Host: values.Get("host"), Repository: values.Get("repository"), Checkout: values.Get("checkout")}
}

func (s *server) writeGitBoard(w http.ResponseWriter, result any, err error) {
	switch {
	case err == nil:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, result)
	case errors.Is(err, githost.ErrInvalidGitBoard):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	case errors.Is(err, githost.ErrGitBoardChanged):
		writeJSON(w, http.StatusConflict, errorBody{Error: "This item changed on the host. Refresh the preview and review the current version.", Code: "git_board_changed"})
	case errors.Is(err, githost.ErrGitBoardDenied):
		writeJSON(w, http.StatusForbidden, errorBody{Error: "The Git host rejected this change. Check your account permissions.", Code: "git_board_denied"})
	case errors.Is(err, githost.ErrGitBoardMergeBlocked):
		writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: err.Error(), Code: "git_board_merge_blocked"})
	case errors.Is(err, githost.ErrGitBoardBranchUpdateBlocked):
		writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: err.Error(), Code: "git_board_branch_update_blocked"})
	default:
		s.failNativeReview(w, err)
	}
}
