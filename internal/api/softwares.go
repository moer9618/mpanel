package api

import (
	"encoding/json"
	"net/http"
)

func (s *Server) handleSoftList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"softwares": s.soft.List()})
}

func (s *Server) handleSoftAction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action  string `json:"action"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := s.soft.Action(r.PathValue("id"), body.Action, body.Version); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
}

func (s *Server) handleSoftVersions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"versions": s.soft.Versions(r.PathValue("id")),
	})
}

func (s *Server) handleSoftLog(w http.ResponseWriter, r *http.Request) {
	log, err := s.soft.Log(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, log)
}

func (s *Server) handleMirrorInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.soft.Mirrors())
}

func (s *Server) handleMirrorSwitch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mirror string `json:"mirror"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Mirror == "" {
		writeErr(w, http.StatusBadRequest, "missing mirror")
		return
	}
	if err := s.soft.SwitchMirror(body.Mirror); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
}
