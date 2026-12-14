package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"panel/internal/soft"
)

func (s *Server) handleSDKList(w http.ResponseWriter, r *http.Request) {
	typ := r.URL.Query().Get("type")
	res, err := s.sdk.List(r.Context(), typ)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSDKDownload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type    string `json:"type"`
		Version string `json:"version"`
	}
	if err := readJSON(r, &req); err != nil || req.Type == "" || req.Version == "" {
		writeErr(w, http.StatusBadRequest, "missing type/version")
		return
	}
	if err := s.sdk.Download(r.Context(), req.Type, req.Version); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// 同步注册软件商店任务：SDK 下载安装日志在商店"日志"入口同样可见，
	// 商店卡片也会显示"安装中"状态（与 docker 官方脚本安装同一机制）
	if softID := soft.SoftIDForSDKType(req.Type); softID != "" {
		if w, f, err := s.soft.StartExternalTask(softID, "install"); err == nil {
			go s.mirrorSDKLog(req.Type, req.Version, w, f)
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
}

// mirrorSDKLog forwards an SDK download's output into the registered store
// task until the SDK task finishes, keeping the store log view in sync.
func (s *Server) mirrorSDKLog(typ, ver string, write func(string), finish func(error)) {
	sent := 0
	// 上限略大于 sdk 下载超时（15min），防止任务状态异常时空转
	for i := 0; i < 20*60; i++ {
		if out, err := s.sdk.Log(typ, ver); err == nil && len(out) > sent {
			write(out[sent:])
			sent = len(out)
		}
		switch s.sdk.Status(typ, ver) {
		case "done":
			finish(nil)
			return
		case "error":
			finish(fmt.Errorf("SDK 下载安装失败"))
			return
		}
		time.Sleep(time.Second)
	}
	finish(fmt.Errorf("日志同步超时"))
}

func (s *Server) handleSDKDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type    string `json:"type"`
		Version string `json:"version"`
	}
	if err := readJSON(r, &req); err != nil || req.Type == "" || req.Version == "" {
		writeErr(w, http.StatusBadRequest, "missing type/version")
		return
	}
	if err := s.sdk.Delete(req.Type, req.Version); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleSDKLog(w http.ResponseWriter, r *http.Request) {
	log, err := s.sdk.Log(r.URL.Query().Get("type"), r.URL.Query().Get("version"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"output": log})
}

// defaultSDK maps a project type to its configured default runtime
// ("type/version"). custom projects have no runtime catalog.

func (s *Server) defaultSDK(projType string) string {
	t := projType
	if t == "custom" || s.store == nil {
		return ""
	}
	v, _ := s.store.GetSetting("sdk_default." + t)
	return v
}

func (s *Server) handleSDKDefaultGet(w http.ResponseWriter, r *http.Request) {
	typ := r.URL.Query().Get("type")
	var val string
	if s.store != nil {
		val, _ = s.store.GetSetting("sdk_default." + typ)
	}
	writeJSON(w, http.StatusOK, map[string]string{"type": typ, "sdk": val})
}

func (s *Server) handleSDKDefaultPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type string `json:"type"`
		SDK  string `json:"sdk"`
	}
	if err := readJSON(r, &req); err != nil || req.Type == "" {
		writeErr(w, http.StatusBadRequest, "missing type")
		return
	}
	typ := req.Type
	// validate the referenced runtime is installed when non-empty
	if req.SDK != "" {
		parts := strings.SplitN(req.SDK, "/", 2)
		if len(parts) != 2 || parts[0] != typ {
			writeErr(w, http.StatusBadRequest, "sdk must be \""+typ+"/version\"")
			return
		}
		if s.sdk.BinDir(req.SDK) == "" {
			writeErr(w, http.StatusBadRequest, "该版本未安装")
			return
		}
	}
	if s.store != nil {
		if err := s.store.SetSetting("sdk_default."+typ, req.SDK); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "sdk": req.SDK})
}
