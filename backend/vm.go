package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ============ 异步开机：每一步错误全部收集 ============

func startVMAsync(run *VMRun, token string) {
	ownerRepo := run.Owner + "/" + run.Repo

	// 1. 安装/校验开机引擎 workflow（内容相同则不重复 PUT，避免 GitHub 重新解析延迟）
	run.setPhase("applying", "正在检查仓库与开机引擎…")
	if err := ensureWorkflow(token, run.Owner, run.Repo); err != nil {
		run.addError("安装开机引擎失败：" + err.Error())
		run.setPhase("error", "开机失败：安装开机引擎出错")
		return
	}

	// 2. 检查 Actions 是否启用（能否列出 workflows）
	wres := ghFull("GET", fmt.Sprintf("https://api.github.com/repos/%s/actions/workflows", ownerRepo), token, nil)
	if wres.Err != nil || wres.Status != 200 {
		run.addError(fmt.Sprintf("检查 GitHub Actions 失败（HTTP %d）：%s", wres.Status, wres.APIErr))
	}

	// 3. 触发 workflow_dispatch，失败时把 GitHub 原始错误带出
	run.setPhase("applying", "正在向 GitHub 申请虚拟机…")
	dres := ghFull("POST", fmt.Sprintf(
		"https://api.github.com/repos/%s/actions/workflows/github-pc.yml/dispatches", ownerRepo),
		token, map[string]any{
			"ref": "main",
			"inputs": map[string]any{
				"os":                run.OS,
				"keepalive_minutes": fmt.Sprintf("%d", run.KeepaliveMin),
				"local_peer":        localPeerURI(),
			},
		})
	if dres.Err != nil || dres.Status != 204 {
		msg := fmt.Sprintf("开机请求被 GitHub 拒绝（HTTP %d）", dres.Status)
		if dres.APIErr != "" {
			msg += "：" + dres.APIErr
		}
		if dres.Err != nil {
			msg += "：" + dres.Err.Error()
		}
		run.addError(msg)
		run.addError("排查建议：确认仓库为公开、Settings → Actions 已启用 Allow all actions、Key 含 workflow 权限")
		run.setPhase("error", "开机失败：GitHub 拒绝了申请")
		return
	}

	run.setPhase("applying", "申请已提交，等待 GitHub 分配虚拟机…")
	dispatchAt := time.Now().Add(-15 * time.Second) // 容忍时钟误差
	pollRun(run, dispatchAt)
}

func ensureWorkflow(token, owner, repo string) error {
	url := fmt.Sprintf("https://api.github.com/repos/%s/%s/contents/%s?ref=main", owner, repo, workflowPath)
	res := ghFull("GET", url, token, nil)
	content := base64.StdEncoding.EncodeToString([]byte(workflowYAML))
	if res.Err == nil && res.Status == 200 {
		var f struct {
			Sha     string `json:"sha"`
			Content string `json:"content"`
		}
		json.Unmarshal(res.Body, &f)
		// 内容一致则不重复提交（避免 GitHub 重新解析 workflow 导致 dispatch 422）
		existing := strings.ReplaceAll(f.Content, "\n", "")
		if existing == content || (len(existing) > 0 && strings.TrimSpace(existing) == strings.TrimSpace(content)) {
			return nil
		}
		return putWorkflow(token, owner, repo, f.Sha)
	}
	if res.Status == 404 {
		return putWorkflow(token, owner, repo, "")
	}
	if res.APIErr != "" {
		return fmt.Errorf("HTTP %d：%s", res.Status, res.APIErr)
	}
	if res.Err != nil {
		return res.Err
	}
	return fmt.Errorf("HTTP %d", res.Status)
}

func putWorkflow(token, owner, repo, sha string) error {
	body := map[string]any{
		"message": "chore: install github-pc vm engine",
		"content": base64.StdEncoding.EncodeToString([]byte(workflowYAML)),
	}
	if sha != "" {
		body["sha"] = sha
	}
	res := ghFull("PUT", fmt.Sprintf("https://api.github.com/repos/%s/%s/contents/%s",
		owner, repo, workflowPath), token, body)
	if res.Err != nil || res.Status >= 300 {
		if res.APIErr != "" {
			return fmt.Errorf("HTTP %d：%s", res.Status, res.APIErr)
		}
		return fmt.Errorf("HTTP %d", res.Status)
	}
	// 刚创建的 workflow 需要几秒被 GitHub Actions 索引，避免立刻 dispatch 触发 422
	time.Sleep(3 * time.Second)
	return nil
}

// ============ 运行状态轮询（含失败日志抓取） ============

func pollRun(run *VMRun, dispatchAt time.Time) {
	ownerRepo := run.Owner + "/" + run.Repo
	failReported := false
	for {
		select {
		case <-run.stopCh:
			return
		default:
		}
		token := getToken()
		if token == "" {
			return
		}
		data, code, err := gh("GET", fmt.Sprintf(
			"https://api.github.com/repos/%s/actions/runs?event=workflow_dispatch&per_page=1", ownerRepo), token, nil)
		if err == nil && code == 200 {
			var runs struct {
				WorkflowRuns []struct {
					ID         int64  `json:"id"`
					Status     string `json:"status"`
					Conclusion string `json:"conclusion"`
					HTMLURL    string `json:"html_url"`
					CreatedAt  string `json:"created_at"`
				} `json:"workflow_runs"`
			}
			if json.Unmarshal(data, &runs) == nil && len(runs.WorkflowRuns) > 0 {
				rr := runs.WorkflowRuns[0]
				created, _ := time.Parse(time.RFC3339, rr.CreatedAt)
				// 只认本次提交之后创建的新 run，避免把昨天的历史任务当成当前开机结果
				if created.Before(dispatchAt) {
					run.setPhase("applying", "已提交申请，等待 GitHub 创建新任务…")
					time.Sleep(5 * time.Second)
					continue
				}
				if rr.ID != run.RunID {
					run.RunID = rr.ID
				}
				switch rr.Status {
				case "queued":
					run.setPhase("applying", "正在排队等待 GitHub 分配虚拟机…")
				case "in_progress":
					if conn := fetchConn(token, ownerRepo, dispatchAt); conn != nil {
						if conn.RunnerPeer != "" && (run.Conn == nil || run.Conn.RunnerPeer != conn.RunnerPeer) {
							go connectRunnerPeers(conn.RunnerPeer)
						}
						run.Conn = conn
						run.setPhase("ready", "虚拟机已就绪，可以连接桌面")
					} else {
						run.setPhase("booting", "虚拟机开机中（安装桌面与组网）…")
					}
				case "completed":
					if rr.Conclusion == "cancelled" {
						run.setPhase("stopped", "虚拟机已关闭")
					} else if rr.Conclusion == "success" {
						run.setPhase("ended", "本次保活时间已用完，虚拟机已自动回收")
					} else {
						if !failReported {
							failReported = true
							collectFailureDiagnostics(run, token, rr.ID, rr.HTMLURL)
						}
						run.setPhase("error", "开机失败：GitHub Actions 运行出错")
					}
					return
				}
			}
		}
		time.Sleep(6 * time.Second)
	}
}

func collectFailureDiagnostics(run *VMRun, token string, runID int64, htmlURL string) {
	if htmlURL != "" {
		run.addError("GitHub 运行记录：" + htmlURL)
	}
	jres := ghFull("GET", fmt.Sprintf(
		"https://api.github.com/repos/%s/actions/runs/%d/jobs", run.Owner+"/"+run.Repo, runID), token, nil)
	if jres.Err != nil || jres.Status != 200 {
		run.addError(fmt.Sprintf("读取失败任务详情失败（HTTP %d）", jres.Status))
		return
	}
	var jobs struct {
		Jobs []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Steps  []struct {
				Name       string `json:"name"`
				Conclusion string `json:"conclusion"`
				Number     int    `json:"number"`
			} `json:"steps"`
		} `json:"jobs"`
	}
	json.Unmarshal(jres.Body, &jobs)
	for _, j := range jobs.Jobs {
		for _, s := range j.Steps {
			if s.Conclusion == "failure" {
				run.addError(fmt.Sprintf("失败步骤 [%s / %s]", j.Name, s.Name))
			}
		}
	}
}

func fetchConn(token, ownerRepo string, dispatchAt time.Time) *ConnInfo {
	raw, code, err := gh("GET", fmt.Sprintf(
		"https://api.github.com/repos/%s/contents/connection.json?t=%d", ownerRepo, time.Now().Unix()), token, nil)
	if err != nil || code != 200 {
		return nil
	}
	var f struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return nil
	}
	var content []byte
	if f.Encoding == "base64" {
		content, _ = base64.StdEncoding.DecodeString(f.Content)
	} else {
		content = []byte(f.Content)
	}
	content = []byte(strings.TrimPrefix(string(content), "\xef\xbb\xbf"))
	var full struct {
		Host              string `json:"host"`
		Port              int    `json:"port"`
		Password          string `json:"password"`
		RunnerPeer        string `json:"runner_peer"`
		Ready             bool   `json:"ready"`
		StartedAt         string `json:"started_at"`
		Protocol          string `json:"protocol"`
		CrossDeskID       string `json:"crossdesk_id"`
		CrossDeskPassword string `json:"crossdesk_password"`
		OS                string `json:"os"`
		Username          string `json:"username"`
	}
	if json.Unmarshal(content, &full) != nil || full.Host == "" || !full.Ready {
		return nil
	}
	// 只认本次开机之后写入的连接信息，避免把上一次虚拟机的地址当成当前桌面
	if full.StartedAt != "" {
		if t, err := time.Parse(time.RFC3339, full.StartedAt); err == nil &&
			t.Before(dispatchAt.Add(-30*time.Second)) {
			return nil
		}
	}
	return &ConnInfo{Host: full.Host, Port: full.Port, Password: full.Password,
		RunnerPeer: full.RunnerPeer, StartedAt: full.StartedAt,
		Protocol: full.Protocol, CrossDeskID: full.CrossDeskID,
		CrossDeskPassword: full.CrossDeskPassword, OS: full.OS, Username: full.Username}
}

func getToken() string {
	state.mu.RLock()
	defer state.mu.RUnlock()
	return state.token
}
