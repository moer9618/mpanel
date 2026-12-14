package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"panel/internal/config"
)

func (s *Server) handleDockerInstall(w http.ResponseWriter, r *http.Request) {
	if dockerAvailable() {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "note": "docker 已安装"})
		return
	}
	if _, err := exec.LookPath("curl"); err != nil {
		writeErr(w, http.StatusBadRequest, "系统无 curl，无法下载安装 Docker")
		return
	}
	dockerInstall.Lock()
	if dockerInstall.running {
		dockerInstall.Unlock()
		writeErr(w, http.StatusConflict, "安装正在进行中")
		return
	}
	dockerInstall.running = true
	dockerInstall.done = false
	dockerInstall.stage = "准备安装"
	dockerInstall.output = ""
	dockerInstall.err = ""
	dockerInstall.Unlock()

	// 同步注册软件商店的 docker 安装任务，让商店"日志"入口能看到同样的输出
	var swWrite func(string)
	var swFinish func(error)
	if w, f, err := s.soft.StartExternalTask("docker", "install"); err == nil {
		swWrite, swFinish = w, f
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()

		// runStep 执行一步安装脚本：更新 stage，输出追加到尾部 200KB 缓冲
		runStep := func(stage, script string) error {
			dockerInstall.Lock()
			dockerInstall.stage = stage
			dockerInstall.Unlock()
			if swWrite != nil {
				swWrite("\n===== " + stage + " =====\n")
			}
			cmd := exec.CommandContext(ctx, "sh", "-c", script)
			out := &tailBuf{max: 256 * 1024}
			cmd.Stdout = out
			cmd.Stderr = out
			err := cmd.Run()
			if len(out.buf) > 0 {
				if swWrite != nil {
					swWrite(string(out.buf))
				}
				dockerInstall.Lock()
				dockerInstall.output += string(out.buf)
				if len(dockerInstall.output) > 200*1024 {
					dockerInstall.output = dockerInstall.output[len(dockerInstall.output)-200*1024:]
				}
				dockerInstall.Unlock()
			}
			return err
		}

		// 优先官方安装脚本（含 compose 插件）；失败回退 apt 安装
		err := runStep("下载并执行 Docker 官方安装脚本", "curl -fsSL https://get.docker.com | sh")
		if err != nil {
			runStep("apt 更新软件源", "apt-get update")
			e2 := runStep("apt 安装 docker.io", "apt-get install -y docker.io")
			runStep("安装 Docker Compose 插件", "apt-get install -y docker-compose-v2 || apt-get install -y docker-compose-plugin || apt-get install -y docker-compose || true")
			if e2 != nil {
				err = e2
			}
		}

		dockerInstall.Lock()
		dockerInstall.stage = "验证安装"
		dockerInstall.Unlock()
		installed := dockerAvailable()

		dockerInstall.Lock()
		dockerInstall.running = false
		dockerInstall.done = true
		dockerInstall.stage = ""
		var finalErr error
		if !installed && dockerInstall.err == "" {
			if err != nil {
				dockerInstall.err = err.Error()
			} else {
				dockerInstall.err = "安装流程结束但 docker 命令不可用"
			}
		}
		if !installed {
			finalErr = fmt.Errorf("%s", dockerInstall.err)
		}
		dockerInstall.Unlock()
		if swFinish != nil {
			swFinish(finalErr)
		}
	}()
	writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
}

func (s *Server) handleDockerInstallStatus(w http.ResponseWriter, r *http.Request) {
	dockerInstall.Lock()
	defer dockerInstall.Unlock()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"running": dockerInstall.running, "done": dockerInstall.done,
		"stage": dockerInstall.stage,
		"error": dockerInstall.err, "output": dockerInstall.output,
		"installed": dockerAvailable(),
	})
}

func dockerAvailable() bool {
	return exec.Command("docker", "version", "--format", "{{.Server.Version}}").Run() == nil
}

func (s *Server) handleDockerContainers(w http.ResponseWriter, r *http.Request) {
	if !dockerAvailable() {
		writeJSON(w, http.StatusOK, map[string]interface{}{"installed": false, "containers": []interface{}{}})
		return
	}
	out, err := exec.Command("docker", "ps", "-a", "--format", "{{json .}}").Output()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "docker 命令执行失败（需 root 或 docker 组权限）")
		return
	}
	containers := []map[string]interface{}{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var c map[string]interface{}
		if json.Unmarshal([]byte(line), &c) == nil {
			containers = append(containers, c)
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"installed": true, "containers": containers})
}

func (s *Server) handleDockerAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	id := r.PathValue("id")
	if strings.ContainsAny(id, "/\\") || id == "" {
		writeErr(w, http.StatusBadRequest, "非法容器 ID")
		return
	}
	var args []string
	switch req.Action {
	case "start":
		args = []string{"start", id}
	case "stop":
		args = []string{"stop", id}
	case "restart":
		args = []string{"restart", id}
	case "rm":
		args = []string{"rm", "-f", id}
	default:
		writeErr(w, http.StatusBadRequest, "未知操作")
		return
	}
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("%v: %s", err, strings.TrimSpace(string(out))))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDockerLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if strings.ContainsAny(id, "/\\") || id == "" {
		writeErr(w, http.StatusBadRequest, "非法容器 ID")
		return
	}
	tail := r.URL.Query().Get("tail")
	if tail == "" {
		tail = "200"
	}
	out, err := exec.Command("docker", "logs", "--tail", tail, id).CombinedOutput()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"output": string(out)})
}

func dockerJSON(args ...string) ([]map[string]interface{}, error) {
	out, err := exec.Command("docker", args...).Output()
	if err != nil {
		return nil, err
	}
	var list []map[string]interface{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]interface{}
		if json.Unmarshal([]byte(line), &m) == nil {
			list = append(list, m)
		}
	}
	return list, nil
}

func dockerCount(args ...string) int {
	out, err := exec.Command("docker", args...).Output()
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

func (s *Server) handleDockerOverview(w http.ResponseWriter, r *http.Request) {
	if !dockerAvailable() {
		writeJSON(w, http.StatusOK, map[string]interface{}{"installed": false})
		return
	}
	ver, _ := exec.Command("docker", "version", "--format", "{{.Server.Version}}").Output()
	info, _ := exec.Command("docker", "info", "--format", "{{json .}}").Output()
	var di map[string]interface{}
	json.Unmarshal(info, &di)
	containers := dockerCount("ps", "-aq")
	images := dockerCount("images", "-q")
	networks := dockerCount("network", "ls", "-q")
	volumes := dockerCount("volume", "ls", "-q")
	svcOut, _ := exec.Command("systemctl", "is-active", "docker").Output()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"installed": true, "version": strings.TrimSpace(string(ver)),
		"service": strings.TrimSpace(string(svcOut)),
		"info":    di, "containers": containers, "images": images, "networks": networks, "volumes": volumes,
	})
}

func (s *Server) handleDockerImages(w http.ResponseWriter, r *http.Request) {
	list, err := dockerJSON("images", "--format", "{{json .}}")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "docker 不可用")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"images": list})
}

func (s *Server) handleDockerNetworks(w http.ResponseWriter, r *http.Request) {
	list, err := dockerJSON("network", "ls", "--format", "{{json .}}")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "docker 不可用")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"networks": list})
}

func (s *Server) handleDockerVolumes(w http.ResponseWriter, r *http.Request) {
	list, err := dockerJSON("volume", "ls", "--format", "{{json .}}")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "docker 不可用")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"volumes": list})
}

func (s *Server) handleDockerSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]interface{}{"results": []interface{}{}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "search", "--limit", "25", "--format", "{{json .}}", q).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if ctx.Err() == context.DeadlineExceeded || strings.Contains(msg, "Client.Timeout") || strings.Contains(msg, "context deadline") {
			writeErr(w, http.StatusGatewayTimeout, "搜索超时：Docker Hub 在国内不可达，请直接输入完整镜像名拉取")
		} else {
			writeErr(w, http.StatusBadGateway, "搜索失败: "+msg)
		}
		return
	}
	var list []map[string]interface{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]interface{}
		if json.Unmarshal([]byte(line), &m) == nil {
			list = append(list, m)
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"results": list})
}

var dockerPulls = struct {
	sync.Mutex
	m map[string]map[string]interface{}
}{m: map[string]map[string]interface{}{}}

func (s *Server) handleDockerPulls(w http.ResponseWriter, r *http.Request) {
	dockerPulls.Lock()
	out := map[string]interface{}{}
	for k, v := range dockerPulls.m {
		out[k] = v
	}
	dockerPulls.Unlock()
	writeJSON(w, http.StatusOK, map[string]interface{}{"pulls": out})
}

func (s *Server) handleDockerPull(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Image string `json:"image"`
	}
	if err := readJSON(r, &req); err != nil || req.Image == "" {
		writeErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	if strings.ContainsAny(req.Image, " \t\n\"'") {
		writeErr(w, http.StatusBadRequest, "非法镜像名")
		return
	}
	// 后台拉取，流式记录进度
	dockerPulls.Lock()
	dockerPulls.m[req.Image] = map[string]interface{}{"status": "pulling", "output": "", "progress": ""}
	dockerPulls.Unlock()
	go func() {
		cmd := exec.Command("docker", "pull", req.Image)
		stdout, _ := cmd.StdoutPipe()
		stderr, _ := cmd.StderrPipe()
		var buf strings.Builder
		scan := func(r io.Reader) {
			sc := bufio.NewScanner(r)
			sc.Buffer(make([]byte, 64*1024), 1024*1024)
			// docker pull 进度用 \r 覆盖行，需同时按 \r 和 \n 切分
			sc.Split(func(data []byte, atEOF bool) (advance int, token []byte, err error) {
				if atEOF && len(data) == 0 {
					return 0, nil, nil
				}
				if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
					return i + 1, data[:i], nil
				}
				if atEOF {
					return len(data), data, nil
				}
				return 0, nil, nil
			})
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line == "" {
					continue
				}
				buf.WriteString(line + "\n")
				if buf.Len() > 8192 {
					b := buf.String()
					buf.Reset()
					buf.WriteString(b[len(b)-4096:])
				}
				dockerPulls.Lock()
				if t, ok := dockerPulls.m[req.Image]; ok {
					t["progress"] = line
				}
				dockerPulls.Unlock()
			}
		}
		_ = cmd.Start()
		go scan(stdout)
		go scan(stderr)
		err := cmd.Wait()
		dockerPulls.Lock()
		full := buf.String()
		if err != nil {
			dockerPulls.m[req.Image] = map[string]interface{}{"status": "error", "output": full}
		} else {
			dockerPulls.m[req.Image] = map[string]interface{}{"status": "done", "output": full}
		}
		dockerPulls.Unlock()
	}()
	writeJSON(w, http.StatusOK, map[string]string{"status": "pulling"})
}

func (s *Server) handleDockerDel(w http.ResponseWriter, r *http.Request) {
	kind, name := r.PathValue("kind"), r.PathValue("name")
	var args []string
	switch kind {
	case "image":
		args = []string{"rmi", name}
	case "network":
		args = []string{"network", "rm", name}
	case "volume":
		args = []string{"volume", "rm", name}
	default:
		writeErr(w, http.StatusBadRequest, "未知类型")
		return
	}
	if strings.ContainsAny(name, "/\\ 	\n") {
		writeErr(w, http.StatusBadRequest, "非法名称")
		return
	}
	if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("%v: %s", err, strings.TrimSpace(string(out))))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ===== Docker Compose 编排 =====
// composeCmd 探测结果带 60s 缓存，避免每次 compose 操作重复 fork 4 个外部进程
var (
	composeCacheMu sync.Mutex
	composeCache   struct {
		base []string
		ok   bool
		at   time.Time
	}
)

func composeCmd() ([]string, bool) {
	composeCacheMu.Lock()
	defer composeCacheMu.Unlock()
	if time.Since(composeCache.at) < 60*time.Second {
		return composeCache.base, composeCache.ok
	}
	var base []string
	ok := false
	if exec.Command("docker", "compose", "version").Run() == nil {
		base, ok = []string{"docker", "compose"}, true
	} else if exec.Command("docker-compose", "version").Run() == nil {
		base, ok = []string{"docker-compose"}, true
	} else {
		for _, p := range []string{"bin/docker-compose", "./docker-compose"} {
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
				if exec.Command(p, "version").Run() == nil {
					base, ok = []string{p}, true
					break
				}
			}
		}
	}
	composeCache.base, composeCache.ok, composeCache.at = base, ok, time.Now()
	return base, ok
}

func composeAvailable() bool { _, ok := composeCmd(); return ok }

func composeFile(dir string) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("目录为空")
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("目录必须是绝对路径")
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("目录不存在")
	}
	for _, name := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("目录中未找到 compose.yaml/compose.yml/docker-compose.yaml/docker-compose.yml")
}

func composeExec(dir string, args ...string) ([]byte, error) {
	base, ok := composeCmd()
	if !ok {
		return nil, fmt.Errorf("未检测到 docker compose（需 Docker Compose v2 插件或 docker-compose）")
	}
	file, err := composeFile(dir)
	if err != nil {
		return nil, err
	}
	cmdArgs := append(append([]string{}, base...), "-f", file)
	cmdArgs = append(cmdArgs, args...)
	return exec.Command(cmdArgs[0], cmdArgs[1:]...).CombinedOutput()
}

func jsonStr(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	case nil:
		return ""
	default:
		return fmt.Sprint(t)
	}
}

func composeGet(m map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s := jsonStr(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func normComposeServices(list []map[string]interface{}) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(list))
	for _, m := range list {
		ports := composeGet(m, "Ports", "PublishedPorts", "PortBindings")
		if ports == "" {
			if pubs, ok := m["Publishers"]; ok {
				ports = jsonStr(pubs)
			}
		}
		out = append(out, map[string]interface{}{
			"name":      composeGet(m, "Name", "Container", "ID"),
			"service":   composeGet(m, "Service", "Name"),
			"state":     composeGet(m, "State", "Status"),
			"status":    composeGet(m, "Status", "State"),
			"image":     composeGet(m, "Image"),
			"ports":     ports,
			"health":    composeGet(m, "Health"),
			"project":   composeGet(m, "Project"),
			"exit_code": m["ExitCode"],
		})
	}
	return out
}

func parseComposePS(out []byte) ([]map[string]interface{}, string) {
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return nil, ""
	}
	var list []map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &list); err == nil {
		return normComposeServices(list), raw
	}
	var maps []map[string]interface{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]interface{}
		if json.Unmarshal([]byte(line), &m) == nil {
			maps = append(maps, m)
		}
	}
	if len(maps) > 0 {
		return normComposeServices(maps), raw
	}
	return nil, raw
}

var dockerComposeTasks = struct {
	sync.Mutex
	m map[string]map[string]interface{}
}{m: map[string]map[string]interface{}{}}

func (s *Server) handleDockerComposePS(w http.ResponseWriter, r *http.Request) {
	if !composeAvailable() {
		writeJSON(w, http.StatusOK, map[string]interface{}{"installed": false, "compose": false, "services": []interface{}{}, "note": "未检测到 docker compose"})
		return
	}
	dir := r.URL.Query().Get("dir")
	file, err := composeFile(dir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := composeExec(dir, "ps", "--format", "json")
	var services []map[string]interface{}
	var raw string
	if err == nil {
		services, raw = parseComposePS(out)
	} else {
		out2, err2 := composeExec(dir, "ps")
		if err2 != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Sprintf("%v: %s", err2, strings.TrimSpace(string(out2))))
			return
		}
		services, raw = parseComposePS(out2)
	}
	resp := map[string]interface{}{"installed": true, "compose": true, "dir": dir, "file": file, "services": services}
	if len(services) == 0 && raw != "" {
		resp["raw"] = raw
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDockerComposeLogs(w http.ResponseWriter, r *http.Request) {
	if !composeAvailable() {
		writeErr(w, http.StatusBadRequest, "未检测到 docker compose")
		return
	}
	dir := r.URL.Query().Get("dir")
	service := r.URL.Query().Get("service")
	tail := r.URL.Query().Get("tail")
	if tail == "" {
		tail = "200"
	}
	n, err := strconv.Atoi(tail)
	if err != nil || n <= 0 || n > 2000 {
		n = 200
	}
	if service != "" && (service == "." || service == ".." || strings.ContainsAny(service, "/\\ \t\n\"'")) {
		writeErr(w, http.StatusBadRequest, "非法服务名")
		return
	}
	args := []string{"logs", "--no-color", "--tail", strconv.Itoa(n)}
	if service != "" {
		args = append(args, service)
	}
	out, err := composeExec(dir, args...)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("%v: %s", err, strings.TrimSpace(string(out))))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"output": string(out)})
}

func (s *Server) handleDockerComposeTasks(w http.ResponseWriter, r *http.Request) {
	dockerComposeTasks.Lock()
	out := map[string]interface{}{}
	for k, v := range dockerComposeTasks.m {
		out[k] = v
	}
	dockerComposeTasks.Unlock()
	writeJSON(w, http.StatusOK, map[string]interface{}{"tasks": out})
}

func composeActionArgs(action, service string) ([]string, error) {
	switch action {
	case "up":
		args := []string{"up", "-d"}
		if service != "" {
			args = append(args, service)
		}
		return args, nil
	case "upbuild":
		args := []string{"up", "-d", "--build"}
		if service != "" {
			args = append(args, service)
		}
		return args, nil
	case "update":
		args := []string{"up", "-d", "--pull", "always"}
		if service != "" {
			args = append(args, service)
		}
		return args, nil
	case "down":
		if service != "" {
			return nil, fmt.Errorf("down 不支持指定服务")
		}
		return []string{"down"}, nil
	case "restart", "stop", "start", "pull":
		args := []string{action}
		if service != "" {
			args = append(args, service)
		}
		return args, nil
	default:
		return nil, fmt.Errorf("未知操作")
	}
}

func (s *Server) handleDockerComposeAction(w http.ResponseWriter, r *http.Request) {
	if !composeAvailable() {
		writeErr(w, http.StatusBadRequest, "未检测到 docker compose")
		return
	}
	var req struct {
		Dir     string `json:"dir"`
		Action  string `json:"action"`
		Service string `json:"service"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	if _, err := composeFile(req.Dir); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Service != "" && (req.Service == "." || req.Service == ".." || strings.ContainsAny(req.Service, "/\\ \t\n\"'")) {
		writeErr(w, http.StatusBadRequest, "非法服务名")
		return
	}
	args, err := composeActionArgs(req.Action, req.Service)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := fmt.Sprintf("c%d", time.Now().UnixNano())
	task := map[string]interface{}{"id": id, "dir": req.Dir, "action": req.Action, "service": req.Service,
		"status": "running", "output": "", "started": time.Now().Unix(), "finished": 0}
	dockerComposeTasks.Lock()
	dockerComposeTasks.m[id] = task
	dockerComposeTasks.Unlock()
	go func() {
		out, err := composeExec(req.Dir, args...)
		status := "done"
		if err != nil {
			status = "error"
		}
		sOut := string(out)
		if len(sOut) > 200000 {
			sOut = sOut[len(sOut)-200000:]
		}
		dockerComposeTasks.Lock()
		task["status"] = status
		task["output"] = sOut
		task["finished"] = time.Now().Unix()
		if err != nil {
			task["error"] = err.Error()
		}
		dockerComposeTasks.Unlock()
	}()
	writeJSON(w, http.StatusOK, map[string]string{"status": "started", "id": id})
}

func composeFileForEdit(dir string) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("目录为空")
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("目录必须是绝对路径")
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("目录不存在")
	}
	if p, err := composeFile(dir); err == nil {
		return p, nil
	}
	return filepath.Join(dir, "compose.yaml"), nil
}

func (s *Server) handleDockerComposeFileGet(w http.ResponseWriter, r *http.Request) {
	path, err := composeFileForEdit(r.URL.Query().Get("dir"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	content := ""
	exists := false
	data, err := os.ReadFile(path)
	if err == nil {
		exists = true
		content = string(data)
	} else if !os.IsNotExist(err) {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"file": path, "content": content, "exists": exists})
}

func (s *Server) handleDockerComposeFilePut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir     string `json:"dir"`
		Content string `json:"content"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.Content == "" {
		writeErr(w, http.StatusBadRequest, "内容为空")
		return
	}
	if len(req.Content) > 1<<20 {
		writeErr(w, http.StatusBadRequest, "文件过大（上限 1MB）")
		return
	}
	path, err := composeFileForEdit(req.Dir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	backup := ""
	if data, err := os.ReadFile(path); err == nil {
		backupPath := path + ".bak-" + time.Now().Format("20060102-150405")
		if werr := os.WriteFile(backupPath, data, 0644); werr == nil {
			backup = backupPath
		}
	}
	if err := os.WriteFile(path, []byte(req.Content), 0644); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"file": path, "backup": backup})
}

func (s *Server) handleDockerComposeBrowse(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		path = "/"
	}
	if !filepath.IsAbs(path) {
		writeErr(w, http.StatusBadRequest, "目录必须是绝对路径")
		return
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	path = abs
	st, err := os.Stat(path)
	if err != nil || !st.IsDir() {
		writeErr(w, http.StatusBadRequest, "目录不存在")
		return
	}
	ents, err := os.ReadDir(path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	dirs := []map[string]string{}
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dirs = append(dirs, map[string]string{"name": e.Name(), "path": filepath.Join(path, e.Name())})
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i]["name"] < dirs[j]["name"] })
	if len(dirs) > 500 {
		dirs = dirs[:500]
	}
	parent := filepath.Dir(path)
	if parent == path {
		parent = ""
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"path": path, "parent": parent, "dirs": dirs})
}

// ===== Docker 镜像加速 =====

func dockerDaemonPath() string { return "/etc/docker/daemon.json" }

func (s *Server) handleDockerMirror(w http.ResponseWriter, r *http.Request) {
	data, err := os.ReadFile(dockerDaemonPath())
	mirrors := []string{}
	if err == nil {
		var cfg map[string]interface{}
		if json.Unmarshal(data, &cfg) == nil {
			if ms, ok := cfg["registry-mirrors"].([]interface{}); ok {
				for _, m := range ms {
					if str, ok := m.(string); ok {
						mirrors = append(mirrors, str)
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"mirrors": mirrors})
}

func (s *Server) handleDockerMirrorSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mirrors []string `json:"mirrors"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	clean := []string{}
	for _, m := range req.Mirrors {
		m = strings.TrimSpace(m)
		if m != "" {
			clean = append(clean, m)
		}
	}
	cfg := map[string]interface{}{"registry-mirrors": clean}
	data, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.MkdirAll("/etc/docker", 0755); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(dockerDaemonPath(), append(data, '\n'), 0644); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// 重启 docker 生效
	_ = exec.Command("systemctl", "restart", "docker").Run()
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleDBCreds GET/PUT /api/dbs/creds — 读写服务端保存的数据库连接凭据

func (s *Server) handleDBCreds(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{"creds": s.cfg.DBCreds})
		return
	}
	var body struct {
		Creds map[string]config.DBCred `json:"creds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
		return
	}
	if s.cfg.DBCreds == nil {
		s.cfg.DBCreds = map[string]config.DBCred{}
	}
	for k, v := range body.Creds {
		if k == "mysql" || k == "redis" {
			s.cfg.DBCreds[k] = v
		}
	}
	if s.store != nil {
		if b, err := json.Marshal(s.cfg.DBCreds); err == nil {
			_ = s.store.SetSetting("cfg.db_creds", string(b))
		}
	}
	if err := s.saveFileConfig(); err != nil {
		http.Error(w, `{"error":"save failed"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
