package httpapi

import (
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/scheduler"
)

func (s *server) scheduledTaskRoutes() {
	tasks := s.cfg.ScheduledTasks
	if tasks == nil {
		return
	}
	s.mux.HandleFunc("GET /api/scheduled-tasks", func(w http.ResponseWriter, r *http.Request) {
		result, err := tasks.List(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	save := func(w http.ResponseWriter, r *http.Request) {
		var input app.ScheduledTaskInput
		if !decode(w, r, &input) {
			return
		}
		result, err := tasks.Save(r.Context(), r.PathValue("task"), input)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	}
	s.mux.HandleFunc("POST /api/scheduled-tasks", save)
	s.mux.HandleFunc("POST /api/scheduled-tasks/cron-preview", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Name     string `json:"name"`
			Cwd      string `json:"cwd"`
			Cron     string `json:"cron"`
			Timezone string `json:"timezone"`
		}
		if !decode(w, r, &input) {
			return
		}
		runs, err := tasks.PreviewCron(input.Name, input.Cwd, input.Cron, input.Timezone)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, runs)
	})
	s.mux.HandleFunc("PUT /api/scheduled-tasks/{task}", save)
	s.mux.HandleFunc("DELETE /api/scheduled-tasks/{task}", func(w http.ResponseWriter, r *http.Request) {
		if err := tasks.Delete(r.Context(), r.PathValue("task")); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("POST /api/scheduled-tasks/{task}/run", func(w http.ResponseWriter, r *http.Request) {
		run, err := tasks.RunNow(r.Context(), r.PathValue("task"), r.URL.Query().Get("loopVersion"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, run)
	})
	s.mux.HandleFunc("GET /api/scheduled-tasks/{task}/runs", func(w http.ResponseWriter, r *http.Request) {
		runs, err := tasks.Runs(r.Context(), r.PathValue("task"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, runs)
	})
	s.scheduledLoopRoutes(tasks)
}

func (s *server) scheduledLoopRoutes(tasks *scheduler.ScheduledTasks) {
	s.mux.HandleFunc("POST /api/scheduled-tasks/sync-loops", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Cwd string `json:"cwd"`
		}
		if !decode(w, r, &input) {
			return
		}
		result, err := tasks.SyncLoops(r.Context(), input.Cwd)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	s.mux.HandleFunc("GET /api/scheduled-tasks/{task}/loop", func(w http.ResponseWriter, r *http.Request) {
		doc, err := tasks.LoopDocument(r.Context(), r.PathValue("task"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, doc)
	})
	s.mux.HandleFunc("PUT /api/scheduled-tasks/{task}/loop", func(w http.ResponseWriter, r *http.Request) {
		var doc scheduler.LoopDocument
		if !decode(w, r, &doc) {
			return
		}
		if err := tasks.SaveLoopDocument(r.Context(), r.PathValue("task"), doc.Version, doc.Markdown); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("PUT /api/scheduled-tasks/{task}/loop/enabled", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Version string `json:"version"`
			Enabled *bool  `json:"enabled"`
		}
		if !decode(w, r, &input) {
			return
		}
		if input.Enabled == nil {
			s.fail(w, app.ErrInvalidScheduledTask)
			return
		}
		if err := tasks.SetLoopEnabled(r.Context(), r.PathValue("task"), input.Version, *input.Enabled); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.mux.HandleFunc("DELETE /api/scheduled-tasks/{task}/loop", func(w http.ResponseWriter, r *http.Request) {
		if err := tasks.DeleteLoop(r.Context(), r.PathValue("task"), r.URL.Query().Get("version")); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
