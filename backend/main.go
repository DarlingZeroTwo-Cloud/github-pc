package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ============ 全局状态 ============

type ConnInfo struct {
	Host              string `json:"host"`
	Port              int    `json:"port"`
	Password          string `json:"password"`
	RunnerPeer        string `json:"runner_peer,omitempty"`
	StartedAt         string `json:"started_at,omitempty"`
	Protocol          string `json:"protocol,omitempty"`            // vnc | crossdesk | rdp
	CrossDeskID       string `json:"crossdesk_id,omitempty"`        // 9 位设备 ID
	CrossDeskPassword string `json:"crossdesk_password,omitempty"`  // 6 位连接密码
	OS                string `json:"os,omitempty"`                  // linux | windows | macos
	Username          string `json:"username,omitempty"`            // RDP 用户名
}

type VMRun struct {
	Owner        string    `json:"owner"`
	Repo         string    `json:"repo"`
	OS           string    `json:"os"`
	RunID        int64     `json:"run_id"`
	Phase        string    `json:"phase"` // applying|booting|ready|ended|stopped|error
	PhaseText    string    `json:"phase_text"`
	Conn         *ConnInfo `json:"conn,omitempty"`
	StartedAt    time.Time `json:"started_at"`
	KeepaliveMin int       `json:"keepalive_minutes"`
	StopAt       time.Time `json:"stop_at"`
	Errors       []string  `json:"errors"`     // 全部错误一次性收集
	Timeline     []string  `json:"timeline"`   // 进度时间线
	LastError    string    `json:"last_error"` // 兼容旧字段
	stopCh       chan struct{}
}

func (r *VMRun) addError(msg string) {
	r.Errors = append(r.Errors, msg)
	r.LastError = msg
	logLine("[ERROR] " + msg)
}

func (r *VMRun) setPhase(phase, text string) {
	if r.Phase == phase && r.PhaseText == text {
		return
	}
	r.Phase = phase
	r.PhaseText = text
	stamp := time.Now().Format("15:04:05")
	r.Timeline = append(r.Timeline, fmt.Sprintf("%s  %s", stamp, text))
	logLine(fmt.Sprintf("[%s] %s (%s)", phase, text, r.Owner+"/"+r.Repo))
}

func (r *VMRun) snapshot() VMRun {
	cp := *r
	cp.Errors = append([]string{}, r.Errors...)
	cp.Timeline = append([]string{}, r.Timeline...)
	return cp
}

type AppState struct {
	mu     sync.RWMutex
	token  string
	user   string
	vmRuns map[string]*VMRun // key: "owner/repo"
}

var state = &AppState{vmRuns: map[string]*VMRun{}}

// ============ 日志落盘（便于一键反馈 bug） ============

func logLine(s string) {
	line := time.Now().Format("2006-01-02 15:04:05") + " " + s + "\n"
	fmt.Print(line)
	dir := dataDir()
	os.MkdirAll(dir, 0755)
	f, err := os.OpenFile(filepath.Join(dir, "backend.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err == nil {
		f.WriteString(line)
		f.Close()
	}
}

// ============ GitHub API 客户端 ============

type ghResult struct {
	Body   []byte
	Status int
	Err    error
	APIErr string // GitHub 返回的 message
}

func gh(method, url, token string, body any) ([]byte, int, error) {
	r := ghFull(method, url, token, body)
	return r.Body, r.Status, r.Err
}

func ghFull(method, url, token string, body any) ghResult {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		return ghResult{Err: err}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "GitHubPC/2.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return ghResult{Err: err, Status: 0}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var e struct {
		Message string `json:"message"`
	}
	json.Unmarshal(data, &e)
	return ghResult{Body: data, Status: resp.StatusCode, Err: nil, APIErr: e.Message}
}

// ============ JSON 响应 ============

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, errs ...string) {
	writeJSON(w, code, map[string]any{"error": strings.Join(errs, "；"), "errors": errs})
}

// ============ API Handlers ============

// POST /api/login {"key": "..."}
func handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key string `json:"key"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	key := strings.TrimSpace(req.Key)
	if key == "" {
		fail(w, 400, "请填写 GitHub Key")
		return
	}
	res := ghFull("GET", "https://api.github.com/user", key, nil)
	if res.Err != nil || res.Status != 200 {
		fail(w, 401, fmt.Sprintf("Key 无效或网络错误（HTTP %d）：%s", res.Status, res.APIErr))
		return
	}
	var u struct {
		Login string `json:"login"`
	}
	json.Unmarshal(res.Body, &u)
	state.mu.Lock()
	state.token = key
	state.user = u.Login
	state.mu.Unlock()
	saveToken(key)
	logLine("login ok: " + u.Login)
	writeJSON(w, 200, map[string]string{"user": u.Login})
}

// GET /api/repos
func handleRepos(w http.ResponseWriter, r *http.Request) {
	token, ok := requireToken(w)
	if !ok {
		return
	}
	data, code, err := gh("GET", "https://api.github.com/user/repos?per_page=100&sort=updated&affiliation=owner", token, nil)
	if err != nil || code != 200 {
		fail(w, 502, fmt.Sprintf("获取仓库列表失败（HTTP %d）", code))
		return
	}
	var repos []struct {
		Name        string `json:"name"`
		FullName    string `json:"full_name"`
		Private     bool   `json:"private"`
		Description string `json:"description"`
		UpdatedAt   string `json:"updated_at"`
	}
	json.Unmarshal(data, &repos)
	out := make([]map[string]any, 0)
	for _, rp := range repos {
		out = append(out, map[string]any{
			"name": rp.Name, "full_name": rp.FullName, "private": rp.Private,
			"description": rp.Description, "updated_at": rp.UpdatedAt,
		})
	}
	writeJSON(w, 200, map[string]any{"repos": out})
}

// POST /api/repos {"name": "..."} —— 默认公开
func handleCreateRepo(w http.ResponseWriter, r *http.Request) {
	token, ok := requireToken(w)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	name := strings.TrimSpace(req.Name)
	if name == "" {
		fail(w, 400, "请填写仓库名称")
		return
	}
	res := ghFull("POST", "https://api.github.com/user/repos", token, map[string]any{
		"name": name, "private": false,
		"description": "GitHub PC 云虚拟机仓库（由 GitHub PC 自动创建）",
		"auto_init":   true,
	})
	if res.Err != nil || res.Status >= 300 {
		msg := "创建仓库失败"
		if res.APIErr != "" {
			msg += "：" + res.APIErr
		}
		fail(w, 502, msg)
		return
	}
	var repo struct {
		FullName string `json:"full_name"`
	}
	json.Unmarshal(res.Body, &repo)
	writeJSON(w, 200, map[string]string{"full_name": repo.FullName})
}

// POST /api/vm/start —— 立即返回，异步执行全流程；错误全部收集到 run.Errors
func handleVMStart(w http.ResponseWriter, r *http.Request) {
	token, ok := requireToken(w)
	if !ok {
		return
	}
	var req struct {
		Repo      string `json:"repo"`
		OS        string `json:"os"`
		Keepalive int    `json:"keepalive_minutes"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	if req.OS == "" {
		req.OS = "linux"
	}
	if req.Keepalive <= 0 {
		req.Keepalive = 330
	}
	parts := strings.Split(strings.TrimSpace(req.Repo), "/")
	if len(parts) != 2 {
		fail(w, 400, "仓库格式应为 owner/name")
		return
	}
	owner, repo := parts[0], parts[1]

	run := &VMRun{
		Owner: owner, Repo: repo, OS: req.OS,
		Phase: "applying", StartedAt: time.Now(), KeepaliveMin: req.Keepalive,
		StopAt: time.Now().Add(time.Duration(req.Keepalive) * time.Minute),
		stopCh: make(chan struct{}),
	}
	key := owner + "/" + repo
	state.mu.Lock()
	if old, ok := state.vmRuns[key]; ok && old.stopCh != nil {
		select {
		case <-old.stopCh:
		default:
			close(old.stopCh)
		}
	}
	state.vmRuns[key] = run
	state.mu.Unlock()

	// 立即返回，让 UI 马上进入进度窗口；后续步骤在后台跑并持续更新状态
	go startVMAsync(run, token)
	go ensureNetwork()
	writeJSON(w, 200, map[string]any{"ok": true, "phase": run.Phase, "repo": key})
}

// POST /api/vm/stop {"repo": "owner/name"}
func handleVMStop(w http.ResponseWriter, r *http.Request) {
	token, ok := requireToken(w)
	if !ok {
		return
	}
	var req struct {
		Repo string `json:"repo"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	state.mu.RLock()
	run := state.vmRuns[strings.TrimSpace(req.Repo)]
	state.mu.RUnlock()
	if run == nil || run.RunID == 0 {
		fail(w, 404, "当前没有运行中的虚拟机")
		return
	}
	gh("POST", fmt.Sprintf("https://api.github.com/repos/%s/%s/actions/runs/%d/cancel", run.Owner, run.Repo, run.RunID), token, nil)
	if run.stopCh != nil {
		select {
		case <-run.stopCh:
		default:
			close(run.stopCh)
		}
	}
	run.setPhase("stopped", "虚拟机已关闭")
	writeJSON(w, 200, map[string]any{"ok": true})
}

// GET /api/vm/status?repo=owner/name
func handleVMStatus(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	state.mu.RLock()
	run := state.vmRuns[repo]
	var snap *VMRun
	if run != nil {
		cp := run.snapshot()
		snap = &cp
	}
	state.mu.RUnlock()
	if snap == nil {
		writeJSON(w, 200, map[string]any{"phase": "idle", "errors": []string{}, "timeline": []string{}})
		return
	}
	remaining := time.Until(snap.StopAt).Minutes()
	if remaining < 0 {
		remaining = 0
	}
	resp := map[string]any{
		"phase": snap.Phase, "phase_text": snap.PhaseText,
		"os": snap.OS, "run_id": snap.RunID,
		"keepalive_remaining_min": int(remaining),
		"keepalive_total_min":     snap.KeepaliveMin,
		"stop_at":                 snap.StopAt.Format(time.RFC3339),
		"errors":                  snap.Errors,
		"timeline":                snap.Timeline,
	}
	if snap.LastError != "" {
		resp["last_error"] = snap.LastError
	}
	if snap.Conn != nil {
		resp["conn"] = tunnelConnForClient(snap.Conn)
	}
	writeJSON(w, 200, resp)
}

// GET /api/vm/list —— 列出所有已开机 / 开机中的机器，供左侧设备列表按系统分组展示
func handleVMList(w http.ResponseWriter, r *http.Request) {
	state.mu.RLock()
	items := make([]map[string]any, 0, len(state.vmRuns))
	for key, run := range state.vmRuns {
		cp := run.snapshot()
		phase := cp.Phase
		if phase == "idle" || phase == "ended" || phase == "stopped" || phase == "error" {
			continue
		}
		remaining := int(time.Until(cp.StopAt).Minutes())
		if remaining < 0 {
			remaining = 0
		}
		item := map[string]any{
			"repo": key, "os": cp.OS, "phase": phase, "phase_text": cp.PhaseText,
			"keepalive_remaining_min": remaining, "run_id": cp.RunID,
			"ready": phase == "ready",
		}
		if cp.Conn != nil {
			item["conn"] = tunnelConnForClient(cp.Conn)
		}
		items = append(items, item)
	}
	state.mu.RUnlock()
	writeJSON(w, 200, map[string]any{"machines": items})
}

// GET /api/net/status
func handleNetStatus(w http.ResponseWriter, r *http.Request) {
	ip := easytierIP()
	writeJSON(w, 200, map[string]any{
		"running": ip != "", "ip": ip,
		"engine": "darling-net (EasyTier)",
	})
}

// GET /api/diagnose —— 一次性全链路体检，返回全部检查项和全部错误
func handleDiagnose(w http.ResponseWriter, r *http.Request) {
	token, ok := requireToken(w)
	if !ok {
		fail(w, 401, "尚未登录，无法诊断")
		return
	}
	checks, repo := diagnoseAll(token)
	writeJSON(w, 200, map[string]any{
		"checks": checks,
		"repo":   repo,
	})
}

func requireToken(w http.ResponseWriter) (string, bool) {
	state.mu.RLock()
	t := state.token
	state.mu.RUnlock()
	if t == "" {
		fail(w, 401, "尚未登录（后端重启后 Key 丢失，请重新登录）")
		return "", false
	}
	return t, true
}

func loadSavedToken() {
	b, err := os.ReadFile(filepath.Join(dataDir(), "token"))
	if err != nil {
		return
	}
	key := strings.TrimSpace(string(b))
	if key == "" {
		return
	}
	res := ghFull("GET", "https://api.github.com/user", key, nil)
	if res.Err == nil && res.Status == 200 {
		var u struct {
			Login string `json:"login"`
		}
		json.Unmarshal(res.Body, &u)
		state.mu.Lock()
		state.token = key
		state.user = u.Login
		state.mu.Unlock()
		logLine("restored token for " + u.Login)
	}
}

func saveToken(key string) {
	dir := dataDir()
	os.MkdirAll(dir, 0700)
	os.WriteFile(filepath.Join(dir, "token"), []byte(key), 0600)
}

// restoreActiveVM 后端重启后从连接信息恢复仍在保活中的虚拟机，避免重复申请
func restoreActiveVM() {
	token := getToken()
	if token == "" {
		return
	}
	const ownerRepo = "DarlingZeroTwo-Cloud/github-pc"
	conn := fetchConn(token, ownerRepo, time.Time{})
	if conn == nil || conn.Host == "" {
		return
	}
	if conn.Protocol == "rdp" || strings.HasPrefix(conn.Host, "100.") {
		// Tailscale 网段（RDP 与 macOS VNC）经本机 userspace SOCKS5 检测，避免直连 tailnet IP 失败
		if err := ensureTailscale(); err != nil {
			return
		}
	} else {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", conn.Host, conn.Port), 3*time.Second)
		if err != nil {
			return
		}
		c.Close()
	}
	started, err := time.Parse(time.RFC3339, conn.StartedAt)
	if err != nil {
		started = time.Now()
	}
	vmOS := conn.OS
	if vmOS == "" {
		vmOS = "linux"
	}
	run := &VMRun{
		Owner: "DarlingZeroTwo-Cloud", Repo: "github-pc", OS: vmOS,
		Phase: "ready", PhaseText: "虚拟机已就绪，可以连接桌面", Conn: conn,
		StartedAt: started, StopAt: started.Add(330 * time.Minute), KeepaliveMin: 330,
		stopCh: make(chan struct{}),
	}
	run.setPhase("ready", "已恢复运行中的虚拟机桌面")
	state.mu.Lock()
	state.vmRuns[ownerRepo] = run
	state.mu.Unlock()
	go pollRun(run, started.Add(-20*time.Minute))
	logLine("[restore] active VM " + conn.Host + fmt.Sprintf(":%d", conn.Port))
}

func main() {
	loadSavedToken()
	go ensureNetwork()
	go restoreActiveVM()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", handleLogin)
	mux.HandleFunc("/api/repos", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			handleCreateRepo(w, r)
		} else {
			handleRepos(w, r)
		}
	})
	mux.HandleFunc("/api/vm/start", handleVMStart)
	mux.HandleFunc("/api/vm/stop", handleVMStop)
	mux.HandleFunc("/api/vm/status", handleVMStatus)
	mux.HandleFunc("/api/vm/list", handleVMList)
	mux.HandleFunc("/api/net/status", handleNetStatus)
	mux.HandleFunc("/api/diagnose", handleDiagnose)
	mux.HandleFunc("/api/crossdesk/launch", handleCrossDeskLaunch)
	mux.HandleFunc("/api/rdp/launch", handleRDPLaunch)
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"pong": "github-pc-backend", "version": "2.0"})
	})

	logLine("[GitHubPC-Backend 2.0] listening on 127.0.0.1:7788")
	if err := http.ListenAndServe("127.0.0.1:7788", cors(mux)); err != nil {
		logLine("listen error: " + err.Error())
	}
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == "OPTIONS" {
			w.WriteHeader(204)
			return
		}
		next.ServeHTTP(w, r)
	})
}
