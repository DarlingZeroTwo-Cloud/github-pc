package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ============ Tailscale + RDP 一键拉起 ============
// 本机无 sudo、内核无 tun 模块，故 tailscaled 以 userspace-networking + SOCKS5 运行；
// 连 Windows runner 的 tailnet IP:3389 时通过本地 SOCKS5 转发，再交给 xfreerdp。

const (
	tsBin       = "/home/darling/opt/tailscale/tailscale"
	tsDaemonBin = "/home/darling/opt/tailscale/tailscaled"
	tsStateDir  = "/home/darling/.local/state/tailscale"
	tsSock      = "/home/darling/.local/state/tailscale/tailscaled.sock"
	tsSocksPort = "1055"
	rdpLocalPort = "13389"
	rdpEnv      = "/home/darling/tools/mamba/envs/rdp"
)

type rdpLaunchReq struct {
	Host     string `json:"host"`     // tailnet IP，如 100.x.x.x
	Port     int    `json:"port"`     // 默认 3389
	Username string `json:"username"`
	Password string `json:"password"`
}

// ensureTailscale 确保用户态 tailscaled 在线并已加入 tailnet
func ensureTailscale() error {
	if _, err := os.Stat(tsBin); err != nil {
		return fmt.Errorf("Tailscale 未安装: %s", tsBin)
	}
	// 若 daemon 未运行则启动
	if _, err := net.DialTimeout("unix", tsSock, 500*time.Millisecond); err != nil {
		os.MkdirAll(tsStateDir, 0755)
		cmd := exec.Command(tsDaemonBin,
			"--state="+filepath.Join(tsStateDir, "tailscaled.state"),
			"--socket="+tsSock,
			"--tun=userspace-networking",
			"--socks5-server=127.0.0.1:"+tsSocksPort)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("启动 tailscaled 失败: %v", err)
		}
		time.Sleep(2 * time.Second)
	}
	// 确认已登录
	out, _ := exec.Command(tsBin, "--socket="+tsSock, "status").CombinedOutput()
	if strings.Contains(string(out), "Logged out") || strings.Contains(string(out), "NeedsLogin") {
		return fmt.Errorf("Tailscale 尚未登录，请先用 auth key 上线")
	}
	return nil
}

// startSocksForward 启动本地端口 -> tailscale SOCKS5 -> host:port 转发器
func startSocksForward(host string, port int) error {
	script := "/home/darling/opt/socks5-forward.py"
	if _, err := os.Stat(script); err != nil {
		return fmt.Errorf("转发器缺失: %s", script)
	}
	// 若已有转发器指向相同目标，直接复用
	if out, err := exec.Command("pgrep", "-af", "socks5-forward.py").Output(); err == nil &&
		strings.Contains(string(out), host) && strings.Contains(string(out), fmt.Sprintf("%d", port)) {
		return nil
	}
	exec.Command("pkill", "-f", "socks5-forward.py").Run()
	time.Sleep(300 * time.Millisecond)
	cmd := exec.Command("python3", script, rdpLocalPort, host, fmt.Sprintf("%d", port), "127.0.0.1", tsSocksPort)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	time.Sleep(600 * time.Millisecond)
	return nil
}

// handleRDPLaunch 拉起 Windows RDP 桌面窗口
func handleRDPLaunch(w http.ResponseWriter, r *http.Request) {
	var req rdpLaunchReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, 400, "参数错误: "+err.Error())
		return
	}
	if req.Host == "" {
		fail(w, 400, "缺少 host（tailnet IP）")
		return
	}
	if req.Port == 0 {
		req.Port = 3389
	}
	if err := ensureTailscale(); err != nil {
		fail(w, 500, err.Error())
		return
	}
	if err := startSocksForward(req.Host, req.Port); err != nil {
		fail(w, 500, err.Error())
		return
	}
	// 使用已验证的启动脚本（宿主机兼容层 FreeRDP + 独立加载器，避免 glibc 混用崩溃）
	launcher := "/home/darling/opt/rdp-connect.sh"
	if _, err := os.Stat(launcher); err != nil {
		fail(w, 500, "RDP 启动脚本未就绪: "+launcher)
		return
	}
	cmd := exec.Command(launcher, req.Host, req.Username, req.Password, fmt.Sprintf("%d", req.Port))
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fail(w, 500, "拉起 xfreerdp 失败: "+err.Error())
		return
	}
	fmt.Println("[rdp] launched xfreerdp ->", req.Host)
	writeJSON(w, 200, map[string]any{
		"ok": true, "host": req.Host, "port": req.Port,
		"local": "127.0.0.1:" + rdpLocalPort,
	})
}
