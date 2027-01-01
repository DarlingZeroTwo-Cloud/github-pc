package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ============ 全局状态 ============

type AppState struct {
	mu       sync.RWMutex
	token    string
	user     string
	vmRuns   map[string]*VMRun // key: "owner/repo"
}

type VMRun struct {
	Repo        string     `json:"repo"`
	Owner       string     `json:"owner"`
	OS          string     `json:"os"`
	RunID       int64      `json:"run_id"`
	Phase       string     `json:"phase"` // applying|booting|networking|ready|ended|stopped|error
	PhaseText   string     `json:"phase_text"`
	Conn        *ConnInfo  `json:"conn,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	KeepaliveMin int       `json:"keepalive_minutes"`
	StopAt      time.Time  `json:"stop_at"`
	LastError   string     `json:"last_error,omitempty"`
	stopCh      chan struct{}
}

type ConnInfo struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Password string `json:"password"`
}

var state = &AppState{vmRuns: map[string]*VMRun{}}

// ============ GitHub API 客户端 ============

func gh(method, url, token string, body any) ([]byte, int, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "GitHubPC/1.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return data, resp.StatusCode, nil
}

// ============ API Handlers ============

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// POST /api/login {"key": "..."}
func handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct{ Key string `json:"key"` }
	json.NewDecoder(r.Body).Decode(&req)
	key := strings.TrimSpace(req.Key)
	if key == "" {
		fail(w, 400, "请填写 GitHub Key")
		return
	}
	data, code, err := gh("GET", "https://api.github.com/user", key, nil)
	if err != nil || code != 200 {
		fail(w, 401, "Key 无效或网络错误，请检查后重试")
		return
	}
	var u struct{ Login string `json:"login"` }
	json.Unmarshal(data, &u)
	state.mu.Lock()
	state.token = key
	state.user = u.Login
	state.mu.Unlock()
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
		fail(w, 502, "获取仓库列表失败")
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

// POST /api/repos {"name": "..."}
func handleCreateRepo(w http.ResponseWriter, r *http.Request) {
	token, ok := requireToken(w)
	if !ok {
		return
	}
	var req struct{ Name string `json:"name"` }
	json.NewDecoder(r.Body).Decode(&req)
	name := strings.TrimSpace(req.Name)
	if name == "" {
		fail(w, 400, "请填写仓库名称")
		return
	}
	data, code, err := gh("POST", "https://api.github.com/user/repos", token, map[string]any{
		"name": name, "private": true,
		"description": "GitHub PC 云虚拟机仓库（由 GitHub PC 自动创建）",
		"auto_init":   true,
	})
	if err != nil || code >= 300 {
		msg := "创建仓库失败"
		var e struct{ Message string `json:"message"` }
		if json.Unmarshal(data, &e) == nil && e.Message != "" {
			msg += "：" + e.Message
		}
		fail(w, 502, msg)
		return
	}
	var repo struct{ FullName string `json:"full_name"` }
	json.Unmarshal(data, &repo)
	writeJSON(w, 200, map[string]string{"full_name": repo.FullName})
}

// POST /api/vm/start {"repo": "owner/name", "os": "linux|windows|macos", "keepalive_minutes": 330}
func handleVMStart(w http.ResponseWriter, r *http.Request) {
	token, ok := requireToken(w)
	if !ok {
		return
	}
	var req struct {
		Repo       string `json:"repo"`
		OS         string `json:"os"`
		Keepalive  int    `json:"keepalive_minutes"`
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

	// 1. 确保仓库里已安装 github-pc workflow
	if err := ensureWorkflow(token, owner, repo); err != nil {
		fail(w, 502, "安装开机引擎失败："+err.Error())
		return
	}
	// 2. 触发 workflow_dispatch
	_, code, err := gh("POST", fmt.Sprintf(
		"https://api.github.com/repos/%s/%s/actions/workflows/github-pc.yml/dispatches",
		owner, repo), token, map[string]any{
		"ref": "main",
		"inputs": map[string]any{
			"os":                req.OS,
			"keepalive_minutes": fmt.Sprintf("%d", req.Keepalive),
		},
	})
	if err != nil || code != 204 {
		fail(w, 502, "开机请求被 GitHub 拒绝（HTTP "+fmt.Sprint(code)+"），请稍后再试")
		return
	}
	// 3. 登记运行状态 + 启动状态轮询协程
	run := &VMRun{
		Repo: repo, Owner: owner, OS: req.OS,
		Phase: "applying", PhaseText: "正在向 GitHub 申请虚拟机…",
		StartedAt: time.Now(), KeepaliveMin: req.Keepalive,
		StopAt: time.Now().Add(time.Duration(req.Keepalive) * time.Minute),
		stopCh: make(chan struct{}),
	}
	key := owner + "/" + repo
	state.mu.Lock()
	if old, ok := state.vmRuns[key]; ok && old.stopCh != nil {
		close(old.stopCh)
	}
	state.vmRuns[key] = run
	state.mu.Unlock()
	go pollRun(run)
	go ensureNetwork()
	writeJSON(w, 200, map[string]any{"ok": true, "phase": run.Phase})
}

// POST /api/vm/stop {"repo": "owner/name"}
func handleVMStop(w http.ResponseWriter, r *http.Request) {
	token, ok := requireToken(w)
	if !ok {
		return
	}
	var req struct{ Repo string `json:"repo"` }
	json.NewDecoder(r.Body).Decode(&req)
	state.mu.RLock()
	run := state.vmRuns[strings.TrimSpace(req.Repo)]
	state.mu.RUnlock()
	if run == nil || run.RunID == 0 {
		fail(w, 404, "当前没有运行中的虚拟机")
		return
	}
	gh("POST", fmt.Sprintf("https://api.github.com/repos/%s/actions/runs/%d/cancel", run.Repo, run.RunID), token, nil)
	if run.stopCh != nil {
		select {
		case <-run.stopCh:
		default:
			close(run.stopCh)
		}
	}
	run.Phase = "stopped"
	run.PhaseText = "已关闭"
	writeJSON(w, 200, map[string]any{"ok": true})
}

// GET /api/vm/status?repo=owner/name
func handleVMStatus(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	state.mu.RLock()
	run := state.vmRuns[repo]
	var snap *VMRun
	if run != nil {
		cp := *run
		snap = &cp
	}
	token := state.token
	state.mu.RUnlock()
	if snap == nil {
		writeJSON(w, 200, map[string]any{"phase": "idle"})
		return
	}
	// 保活剩余时间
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
	}
	if snap.LastError != "" {
		resp["last_error"] = snap.LastError
	}
	if snap.Conn != nil {
		resp["conn"] = snap.Conn
	}
	_ = token
	writeJSON(w, 200, resp)
}

// GET /api/net — 本机组网状态
func handleNetStatus(w http.ResponseWriter, r *http.Request) {
	ip := easytierIP()
	writeJSON(w, 200, map[string]any{
		"running": ip != "", "ip": ip,
		"engine": "darling-net (EasyTier)",
	})
}

func requireToken(w http.ResponseWriter) (string, bool) {
	state.mu.RLock()
	t := state.token
	state.mu.RUnlock()
	if t == "" {
		fail(w, 401, "尚未登录")
		return "", false
	}
	return t, true
}

func main() {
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
	mux.HandleFunc("/api/net/status", handleNetStatus)
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"pong": "github-pc-backend"})
	})

	fmt.Println("[GitHubPC-Backend] listening on 127.0.0.1:7788")
	if err := http.ListenAndServe("127.0.0.1:7788", cors(mux)); err != nil {
		fmt.Println("listen error:", err)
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
