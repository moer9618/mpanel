package api

import (
	"context"
	"net/http"
	"time"

	"panel/internal/dbs"
	"panel/internal/procs"
)

func (s *Server) handleDBList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"engines": dbs.List()})
}

func (s *Server) handleDBService(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	units, err := dbs.ServiceUnits(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	var lastErr error
	for _, unit := range units {
		out, err := procs.ServiceAction(ctx, unit, req.Action)
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]interface{}{"status": "ok", "unit": unit, "output": out})
			return
		}
		lastErr = err
	}
	writeErr(w, http.StatusInternalServerError, lastErr.Error())
}

func (s *Server) handleMySQLQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		User string `json:"user"`
		Pass string `json:"pass"`
		SQL  string `json:"sql"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	cols, rows, err := dbs.MySQLQuery(r.Context(), req.User, req.Pass, req.SQL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"columns": cols, "rows": rows})
}

func (s *Server) handleMySQLExport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		User string `json:"user"`
		Pass string `json:"pass"`
		DB   string `json:"db"`
	}
	if err := readJSON(r, &req); err != nil || req.DB == "" {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	sql, err := dbs.MySQLDump(r.Context(), req.User, req.Pass, req.DB)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"sql": sql})
}

func (s *Server) handleMySQLImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		User string `json:"user"`
		Pass string `json:"pass"`
		SQL  string `json:"sql"`
	}
	if err := readJSON(r, &req); err != nil || len(req.SQL) > 32<<20 {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := dbs.MySQLExec(r.Context(), req.User, req.Pass, req.SQL); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleRedisOp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op   string                 `json:"op"`
		Addr string                 `json:"addr"`
		Pass string                 `json:"pass"`
		DB   int                    `json:"db"`
		Args map[string]interface{} `json:"args"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	addr := req.Addr
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	res, err := dbs.Ops(r.Context(), addr, req.Pass, req.DB, req.Op, req.Args)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"result": res})
}
