package api

import (
	"net/http"

	"panel/internal/remote"
	"panel/internal/store"
)

func (s *Server) handleExec(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Command    string `json:"command"`
		TimeoutSec int    `json:"timeout_sec"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	res := remote.Run(r.Context(), req.Command, req.TimeoutSec)
	if s.store != nil {
		_ = s.store.AddExecRecord(store.ExecRecord{
			Command: res.Command, Stdout: res.Stdout, Stderr: res.Stderr,
			ExitCode: res.ExitCode, TimedOut: res.TimedOut,
			DurationMs: res.DurationMs, Truncated: res.Truncated,
			CreatedAtMs: res.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleExecHistory(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusOK, []store.ExecRecord{})
		return
	}
	recs, err := s.store.ExecHistory(50)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, recs)
}

// ---------- config ----------

// wwwPath 返回默认站点/备份目录：file_root 为 / 时用 /www/*，否则建在根内避免越狱
