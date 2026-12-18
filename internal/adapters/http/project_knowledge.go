package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/app"
	appknowledge "github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) projectKnowledgeRoutes() {
	if s.cfg.ProjectKnowledge == nil {
		return
	}
	s.mux.HandleFunc("GET /api/project-knowledge", s.projectKnowledge)
	s.mux.HandleFunc("POST /api/project-knowledge", s.projectKnowledge)
	s.mux.HandleFunc("PUT /api/project-knowledge/{entry}", s.projectKnowledge)
	s.mux.HandleFunc("DELETE /api/project-knowledge/{entry}", s.projectKnowledge)
	s.mux.HandleFunc("PUT /api/project-knowledge/{entry}/pin", s.setProjectPin)
	s.mux.HandleFunc("DELETE /api/project-knowledge/{entry}/pin", s.setProjectPin)
	s.mux.HandleFunc("PUT /api/project-knowledge/{entry}/session", s.linkProjectPlanSession)
	s.mux.HandleFunc("POST /api/sessions/{id}/messages/{item}/project-note", s.saveProjectMessageNote)
	if s.cfg.ProjectKnowledgeRuns != nil {
		s.mux.HandleFunc("POST /api/project-knowledge/{entry}/run", s.runProjectEntry)
	}
}

func (s *server) saveProjectMessageNote(w http.ResponseWriter, r *http.Request) {
	note, project, err := s.cfg.ProjectKnowledge.SaveMessageNote(r.Context(), sessionID(r), domain.ItemID(r.PathValue("item")))
	if err != nil {
		s.failProjectKnowledge(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		Folder string              `json:"folder"`
		Note   domain.ProjectEntry `json:"note"`
	}{project.Folder, note})
}

func (s *server) linkProjectPlanSession(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Session  *domain.SessionID `json:"sessionId"`
		Revision int64             `json:"revision"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.Session == nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "provide a session ID or an empty value to unlink the plan"})
		return
	}
	ctx, knowledge := r.Context(), s.cfg.ProjectKnowledge
	scope, err := knowledge.Resolve(ctx, r.URL.Query().Get("folder"))
	if err != nil {
		s.failProjectKnowledge(w, err)
		return
	}
	entry, err := knowledge.LinkPlanSession(ctx, scope, r.PathValue("entry"), input.Revision, *input.Session)
	if err != nil {
		s.failProjectKnowledge(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *server) projectKnowledge(w http.ResponseWriter, r *http.Request) {
	ctx, knowledge := r.Context(), s.cfg.ProjectKnowledge
	scope, err := knowledge.Resolve(ctx, r.URL.Query().Get("folder"))
	if err != nil {
		s.failProjectKnowledge(w, err)
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.listProjectKnowledge(w, r, scope)
		return
	case http.MethodDelete:
		revision, parseErr := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
		if parseErr != nil {
			err = domain.ErrInvalidProjectEntry
			break
		}
		err = knowledge.Delete(ctx, scope, r.PathValue("entry"), revision)
		if err == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	case http.MethodPost, http.MethodPut:
		var input struct {
			Kind      domain.ProjectEntryKind `json:"kind"`
			Title     string                  `json:"title"`
			Body      string                  `json:"body"`
			Done      bool                    `json:"done"`
			Revision  int64                   `json:"revision"`
			PlanID    *string                 `json:"planId"`
			DependsOn *[]string               `json:"dependsOn"`
		}
		if !decode(w, r, &input) {
			return
		}
		entry := domain.ProjectEntry{
			ID: r.PathValue("entry"), Kind: input.Kind, Title: input.Title,
			Body: input.Body, Done: input.Done, Revision: input.Revision,
		}
		if entry.ID != "" {
			previous, getErr := knowledge.Get(ctx, scope, entry.ID)
			if getErr != nil {
				s.failProjectKnowledge(w, getErr)
				return
			}
			entry.PlanID, entry.DependsOn = previous.PlanID, previous.DependsOn
		}
		entry.SetLinks(input.PlanID, input.DependsOn)
		entry, err = knowledge.Save(ctx, scope, entry, false)
		if err == nil {
			writeJSON(w, http.StatusOK, entry)
			return
		}
	}
	s.failProjectKnowledge(w, err)
}

func (s *server) listProjectKnowledge(w http.ResponseWriter, r *http.Request, scope appknowledge.ProjectKnowledgeScope) {
	ctx, knowledge := r.Context(), s.cfg.ProjectKnowledge
	entries, err := knowledge.List(ctx, scope)
	if err != nil {
		s.failProjectKnowledge(w, err)
		return
	}
	session := domain.SessionID(r.URL.Query().Get("session"))
	canPin, err := knowledge.CanPin(ctx, scope, session)
	if err != nil {
		s.failProjectKnowledge(w, err)
		return
	}
	pinned := []string{}
	if canPin {
		pins, err := knowledge.Pins(ctx, scope, session)
		if err != nil {
			s.failProjectKnowledge(w, err)
			return
		}
		for _, entry := range pins {
			pinned = append(pinned, entry.ID)
		}
	}
	writeJSON(w, http.StatusOK, struct {
		appknowledge.ProjectKnowledgeScope
		Entries []domain.ProjectEntry `json:"entries"`
		CanPin  bool                  `json:"canPin"`
		Pinned  []string              `json:"pinned"`
	}{scope, entries, canPin, pinned})
}

func (s *server) setProjectPin(w http.ResponseWriter, r *http.Request) {
	ctx, knowledge := r.Context(), s.cfg.ProjectKnowledge
	scope, err := knowledge.Resolve(ctx, r.URL.Query().Get("folder"))
	if err == nil {
		session := domain.SessionID(r.URL.Query().Get("session"))
		err = knowledge.SetPin(ctx, scope, session, r.PathValue("entry"), r.Method == http.MethodPut)
	}
	if err != nil {
		s.failProjectKnowledge(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) runProjectEntry(w http.ResponseWriter, r *http.Request) {
	var input appknowledge.ProjectEntryRun
	if !decode(w, r, &input) {
		return
	}
	ctx := r.Context()
	scope, err := s.cfg.ProjectKnowledge.Resolve(ctx, r.URL.Query().Get("folder"))
	if err != nil {
		s.failProjectKnowledge(w, err)
		return
	}
	result, err := s.cfg.ProjectKnowledgeRuns.Run(ctx, scope, r.PathValue("entry"), input)
	if err != nil {
		s.failProjectKnowledge(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) failProjectKnowledge(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidProjectEntry), errors.Is(err, appknowledge.ErrProjectKnowledgeFolder),
		errors.Is(err, appknowledge.ErrProjectPinSession), errors.Is(err, appknowledge.ErrProjectPlanSession), errors.Is(err, appknowledge.ErrProjectNoteMessage):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	case errors.Is(err, appknowledge.ErrProjectEntryMissing), errors.Is(err, app.ErrSessionNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	case errors.Is(err, appknowledge.ErrProjectEntryChanged):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}
