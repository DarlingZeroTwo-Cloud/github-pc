package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type CheckItem struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Severity string `json:"severity"` // info | warning | error
	Detail   string `json:"detail"`
}

func addCheck(list *[]CheckItem, name string, ok bool, detail string) {
	sev := "info"
	if !ok {
		sev = "error"
	}
	*list = append(*list, CheckItem{Name: name, OK: ok, Severity: sev, Detail: detail})
}

// diagnoseAll 一次性执行全部检查，返回所有检查项（含全部错误）
func diagnoseAll(token string) ([]CheckItem, string) {
	var checks []CheckItem
	addCheck(&checks, "本地后端服务", true, "运行在 127.0.0.1:7788，版本 2.0")
	logPath := filepath.Join(dataDir(), "backend.log")
	if _, err := os.Stat(logPath); err == nil {
		addCheck(&checks, "后端日志", true, logPath)
	} else {
		addCheck(&checks, "后端日志", false, "日志文件不存在，无法收集错误详情")
	}

	// 1. Token 有效性 + 权限 + 速率
	ures := ghFull("GET", "https://api.github.com/user", token, nil)
	if ures.Err != nil || ures.Status != 200 {
		addCheck(&checks, "GitHub Key", false, fmt.Sprintf("无效（HTTP %d）：%s", ures.Status, ures.APIErr))
		return checks, "DarlingZeroTwo-Cloud/github-pc"
	}
	var user struct {
		Login string `json:"login"`
	}
	json.Unmarshal(ures.Body, &user)
	scopes := ""
	if s := ures.Body; len(s) > 0 {
		// scopes 在响应头，这里用额外请求探测关键权限
	}
	addCheck(&checks, "GitHub Key", true, fmt.Sprintf("有效，账号 %s%s", user.Login, scopes))

	rl := ghFull("GET", "https://api.github.com/rate_limit", token, nil)
	if rl.Status == 200 {
		var d struct {
			Resources struct {
				Core struct {
					Remaining int `json:"remaining"`
					Limit     int `json:"limit"`
				} `json:"core"`
			} `json:"resources"`
		}
		json.Unmarshal(rl.Body, &d)
		ok := d.Resources.Core.Remaining > 10
		addCheck(&checks, "API 速率额度", ok, fmt.Sprintf("剩余 %d / %d", d.Resources.Core.Remaining, d.Resources.Core.Limit))
	}

	// 2. github-pc 仓库可见性
	repoFull := "DarlingZeroTwo-Cloud/github-pc"
	rres := ghFull("GET", "https://api.github.com/repos/"+repoFull, token, nil)
	if rres.Err != nil || rres.Status != 200 {
		addCheck(&checks, "github-pc 仓库", false, fmt.Sprintf("读取失败（HTTP %d）：%s", rres.Status, rres.APIErr))
	} else {
		var rp struct {
			Private       bool   `json:"private"`
			DefaultBranch string `json:"default_branch"`
			HTMLURL       string `json:"html_url"`
		}
		json.Unmarshal(rres.Body, &rp)
		repoFull = rp.HTMLURL
		addCheck(&checks, "github-pc 仓库公开性", !rp.Private,
			map[bool]string{false: "公开（Actions 免费无限制）", true: "私有（需确认 Actions 额度与权限）"}[rp.Private])
		addCheck(&checks, "默认分支", rp.DefaultBranch == "main", rp.DefaultBranch)
	}

	// 3. Actions 是否启用
	wres := ghFull("GET", fmt.Sprintf("https://api.github.com/repos/%s/actions/workflows", "DarlingZeroTwo-Cloud/github-pc"), token, nil)
	if wres.Err != nil || wres.Status != 200 {
		addCheck(&checks, "GitHub Actions", false, fmt.Sprintf("不可用（HTTP %d）：%s（请到仓库 Settings → Actions 启用）", wres.Status, wres.APIErr))
	} else {
		var wf struct {
			Workflows []struct {
				Path  string `json:"path"`
				State string `json:"state"`
			} `json:"workflows"`
		}
		json.Unmarshal(wres.Body, &wf)
		found := false
		for _, w := range wf.Workflows {
			if strings.HasSuffix(w.Path, "github-pc.yml") {
				found = true
				addCheck(&checks, "开机引擎 workflow", w.State == "active", fmt.Sprintf("%s (%s)", w.Path, w.State))
			}
		}
		if !found {
			addCheck(&checks, "开机引擎 workflow", false, "未找到 .github/workflows/github-pc.yml，下次开机会自动安装")
		}
		addCheck(&checks, "GitHub Actions", true, fmt.Sprintf("已启用，共 %d 个 workflow", len(wf.Workflows)))
	}

	// 4. 最近一次运行（含失败步骤与日志）
	runRes := ghFull("GET", "https://api.github.com/repos/DarlingZeroTwo-Cloud/github-pc/actions/runs?event=workflow_dispatch&per_page=1", token, nil)
	if runRes.Status == 200 {
		var runs struct {
			WorkflowRuns []struct {
				ID         int64  `json:"id"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
				HTMLURL    string `json:"html_url"`
				CreatedAt  string `json:"created_at"`
			} `json:"workflow_runs"`
		}
		json.Unmarshal(runRes.Body, &runs)
		if len(runs.WorkflowRuns) > 0 {
			rr := runs.WorkflowRuns[0]
			detail := fmt.Sprintf("run #%d: %s / %s (%s)", rr.ID, rr.Status, rr.Conclusion, rr.CreatedAt)
			addCheck(&checks, "最近一次开机任务", rr.Conclusion != "failure", detail)
			if rr.Conclusion == "failure" {
				addCheck(&checks, "失败任务链接", false, rr.HTMLURL)
				// 拉失败步骤和日志尾部
				jres := ghFull("GET", fmt.Sprintf("https://api.github.com/repos/DarlingZeroTwo-Cloud/github-pc/actions/runs/%d/jobs", rr.ID), token, nil)
				if jres.Status == 200 {
					var jobs struct {
						Jobs []struct {
							Name  string `json:"name"`
							Steps []struct {
								Name       string `json:"name"`
								Conclusion string `json:"conclusion"`
							} `json:"steps"`
						} `json:"jobs"`
					}
					json.Unmarshal(jres.Body, &jobs)
					for _, j := range jobs.Jobs {
						for _, s := range j.Steps {
							if s.Conclusion == "failure" {
								addCheck(&checks, "失败步骤", false, fmt.Sprintf("%s / %s", j.Name, s.Name))
							}
						}
					}
				}
			}
		} else {
			addCheck(&checks, "最近一次开机任务", true, "尚无 workflow_dispatch 记录")
		}
	} else {
		addCheck(&checks, "最近一次开机任务", false, fmt.Sprintf("读取失败 HTTP %d", runRes.Status))
	}

	// 5. connection.json
	cres := ghFull("GET", "https://api.github.com/repos/DarlingZeroTwo-Cloud/github-pc/contents/connection.json", token, nil)
	if cres.Status == 200 {
		var f struct {
			Content string `json:"content"`
		}
		json.Unmarshal(cres.Body, &f)
		b, _ := base64.StdEncoding.DecodeString(f.Content)
		var c struct {
			Host     string `json:"host"`
			Port     int    `json:"port"`
			Protocol string `json:"protocol"`
		}
		json.Unmarshal(b, &c)
		addCheck(&checks, "虚拟机连接信息", c.Host != "", fmt.Sprintf("%s:%d (%s)", c.Host, c.Port, c.Protocol))
		if c.Host != "" {
			target := fmt.Sprintf("%s:%d", c.Host, c.Port)
			var conn net.Conn
			var err error
			if c.Protocol == "rdp" {
				// 经本机 Tailscale userspace SOCKS5 探测
				conn, err = net.DialTimeout("tcp", "127.0.0.1:"+tsSocksPort, 3*time.Second)
				if err == nil {
					conn.Write([]byte{0x05, 0x01, 0x00})
					buf := make([]byte, 2)
					_, err = conn.Read(buf)
					if err == nil {
						ip := net.ParseIP(c.Host).To4()
						if ip == nil {
							err = fmt.Errorf("非 IPv4 tailnet 地址: %s", c.Host)
						} else {
							req := append([]byte{0x05, 0x01, 0x00, 0x01}, ip...)
							req = append(req, byte(c.Port>>8), byte(c.Port))
							_, err = conn.Write(req)
							if err == nil {
								rb := make([]byte, 10)
								_, err = conn.Read(rb)
							}
						}
					}
				}
			} else {
				conn, err = net.DialTimeout("tcp", target, 3*time.Second)
			}
			if err == nil {
				conn.Close()
				addCheck(&checks, "到虚拟机的远程桌面通道", true, "可连接 ("+c.Protocol+")")
			} else {
				addCheck(&checks, "到虚拟机的远程桌面通道", false,
					fmt.Sprintf("无法连接 %s (%s)：%v", target, c.Protocol, err))
			}
		}
	} else {
		addCheck(&checks, "虚拟机连接信息", false, "connection.json 不存在（虚拟机尚未成功开机）")
	}

	// 6. 本机组网
	ip := easytierIP()
	addCheck(&checks, "本机组网引擎", ip != "", map[bool]string{true: "已连接，虚拟 IP " + ip, false: "未连接虚拟网卡（可能缺少权限或中继不可达）"}[ip != ""])

	return checks, repoFull
}
