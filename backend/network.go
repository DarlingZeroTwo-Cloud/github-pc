package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 本机 EasyTier 生命周期：确保二进制存在 → 启动进程 → 上报虚拟 IP。
// 与 darling-net 客户端同款默认凭据：网络名 darling-net / 密钥 darling-free-net，
// 并自动拉取 HMCL 官方免费中继节点（terracotta.glavo.site/nodes）。

const (
	etNetworkName   = "darling-net"
	etNetworkSecret = "darling-free-net"
	etVersion       = "2.7.2"
	nodeListURL     = "https://terracotta.glavo.site/nodes"
)

var etMu sync.RWMutex
var etIP = ""
var etProc *exec.Cmd

type darlingNetCfg struct {
	NetworkName   string   `json:"network_name"`
	NetworkSecret string   `json:"network_secret"`
	VirtualIPv4   string   `json:"virtual_ipv4"`
	RelayNodes    []string `json:"relay_nodes"`
}

// darlingNetConfig 从本机 darling-net 客户端配置与控制面获取同一张免费组网的配置，
// 使本机与 GitHub 虚拟机进入同一个虚拟局域网、经同一专用中继互通。
func darlingNetConfig() *darlingNetCfg {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	statePath := filepath.Join(home, ".config", "darling-net", "state.json")
	b, err := os.ReadFile(statePath)
	if err != nil {
		return nil
	}
	var st struct {
		Token     string `json:"token"`
		NetworkID string `json:"network_id"`
	}
	if json.Unmarshal(b, &st) != nil || st.Token == "" || st.NetworkID == "" {
		return nil
	}
	body, _ := json.Marshal(map[string]string{"node_name": "github-pc-local"})
	portal := os.Getenv("DARLING_PORTAL")
	if portal == "" {
		portal = "https://net.darling02.de5.net"
	}
	req, err := http.NewRequest("POST", portal+"/api/networks/"+st.NetworkID+"/join", strings.NewReader(string(body)))
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+st.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "GitHubPC/2.0")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil
	}
	var out struct {
		OK bool `json:"ok"`
		darlingNetCfg
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil || !out.OK || out.NetworkName == "" {
		return nil
	}
	cfg := out.darlingNetCfg
	return &cfg
}

func dataDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".github-pc")
}

func etDir() string  { return filepath.Join(dataDir(), "bin", "easytier") }
func etCore() string { return filepath.Join(etDir(), "easytier-core") }
func etCLI() string  { return filepath.Join(etDir(), "easytier-cli") }

// ============ 下载 ============

func download(url, dst string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, url)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}

func ensureEasyTier() error {
	if _, err := os.Stat(etCore()); err == nil {
		return nil
	}
	os.MkdirAll(etDir(), 0755)
	arch := runtime.GOARCH // amd64 / arm64
	var url string
	switch runtime.GOOS {
	case "linux":
		url = fmt.Sprintf("https://github.com/EasyTier/EasyTier/releases/download/v%s/easytier-linux-%s-v%s.zip", etVersion, arch, etVersion)
	case "windows":
		url = fmt.Sprintf("https://github.com/EasyTier/EasyTier/releases/download/v%s/easytier-windows-%s-v%s.zip", etVersion, arch, etVersion)
	case "darwin":
		url = fmt.Sprintf("https://github.com/EasyTier/EasyTier/releases/download/v%s/easytier-macos-%s-v%s.zip", etVersion, arch, etVersion)
	default:
		return fmt.Errorf("unsupported OS %s", runtime.GOOS)
	}
	fmt.Println("[net] downloading EasyTier:", url)
	archive := filepath.Join(dataDir(), "et_download.bin")
	if err := download(url, archive); err != nil {
		return fmt.Errorf("下载 EasyTier 失败: %v", err)
	}
	if err := extractZip(archive, dataDir()); err != nil {
		return err
	}
	os.Remove(archive)
	// 解压后目录名 easytier-linux-x86_64-v2.7.2/...，把文件挪到 etDir()
	src := findEasyTierDir(dataDir())
	if src == "" {
		return fmt.Errorf("解压后找不到 easytier 目录")
	}
	for _, f := range []string{"easytier-core", "easytier-cli", "easytier-core.exe", "easytier-cli.exe"} {
		if s := filepath.Join(src, f); fileExists(s) {
			os.Rename(s, filepath.Join(etDir(), f))
		}
	}
	os.RemoveAll(src)
	if runtime.GOOS != "windows" {
		os.Chmod(etCore(), 0755)
		os.Chmod(etCLI(), 0755)
	}
	fmt.Println("[net] EasyTier ready at", etDir())
	return nil
}

func findEasyTierDir(root string) string {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "easytier") {
			return filepath.Join(root, e.Name())
		}
	}
	return ""
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func extractTarGz(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dest, hdr.Name)
		if hdr.Typeflag == tar.TypeDir {
			os.MkdirAll(target, 0755)
			continue
		}
		os.MkdirAll(filepath.Dir(target), 0755)
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		io.Copy(out, tr)
		out.Close()
		os.Chmod(target, 0755)
	}
	return nil
}

func extractZip(archive, dest string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range r.File {
		target := filepath.Join(dest, f.Name)
		if f.FileInfo().IsDir() {
			os.MkdirAll(target, 0755)
			continue
		}
		os.MkdirAll(filepath.Dir(target), 0755)
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			rc.Close()
			return err
		}
		io.Copy(out, rc)
		out.Close()
		rc.Close()
		os.Chmod(target, 0755)
	}
	return nil
}

// ============ 免费中继节点 ============

func fetchPeers() []string {
	resp, err := http.Get(nodeListURL)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var items []json.RawMessage
	if json.NewDecoder(resp.Body).Decode(&items) != nil {
		return nil
	}
	// 每个条目是 {url: "..."} 或字符串，url 指向一个文本，每行一个节点地址
	client := &http.Client{Timeout: 10 * time.Second}
	seen := map[string]bool{}
	var peers []string
	for _, it := range items {
		var obj struct {
			URL string `json:"url"`
		}
		u := ""
		if json.Unmarshal(it, &obj) == nil && obj.URL != "" {
			u = obj.URL
		} else {
			var s string
			if json.Unmarshal(it, &s) == nil {
				u = s
			}
		}
		if u == "" {
			continue
		}
		req, _ := http.NewRequest("GET", u, nil)
		req.Header.Set("User-Agent", "GitHubPC/1.0")
		resp2, err := client.Do(req)
		if err != nil {
			continue
		}
		buf := make([]byte, 65536)
		n, _ := resp2.Body.Read(buf)
		resp2.Body.Close()
		for _, line := range strings.Split(string(buf[:n]), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "tcp://") || strings.HasPrefix(line, "udp://") ||
				strings.HasPrefix(line, "ws://") || strings.HasPrefix(line, "wss://") {
				if !seen[line] {
					seen[line] = true
					peers = append(peers, line)
				}
			}
		}
	}
	return peers
}

// ============ 启动 / 状态 ============

func ensureCommonConnectors() {
	for _, cli := range cliCandidates() {
		if !fileExists(cli) {
			continue
		}
		const portal = "127.0.0.1:15888"
		out, err := exec.Command(cli, "-p", portal, "connector", "list").Output()
		if err != nil {
			continue
		}
		for _, relay := range []string{"wss://relay.darling02.de5.net", "wss://easytier-web-example.zkf.workers.dev"} {
			if !strings.Contains(string(out), relay) {
				exec.Command(cli, "-p", portal, "connector", "add", relay).Run()
			}
		}
		return
	}
}

func ensureNetwork() {
	ensureCommonConnectors()
	if ip := queryIP(); ip != "" {
		etMu.Lock()
		etIP = ip
		etMu.Unlock()
		fmt.Println("[net] reusing running darling-net virtual IP:", ip)
		return
	}
	if err := ensureEasyTier(); err != nil {
		fmt.Println("[net]", err)
		return
	}

	netName, netSecret := etNetworkName, etNetworkSecret
	var peers []string
	if cfg := darlingNetConfig(); cfg != nil {
		netName, netSecret, peers = cfg.NetworkName, cfg.NetworkSecret, cfg.RelayNodes
		fmt.Println("[net] using darling-net control plane, relays:", strings.Join(peers, " "))
	} else {
		peers = append([]string{"wss://relay.darling02.de5.net", "wss://easytier-web-example.zkf.workers.dev", "tcp://public.easytier.cn:11010"}, fetchPeers()...)
	}

	args := []string{
		"--network-name", netName,
		"--network-secret", netSecret,
		"--dhcp",
		"--rpc-portal", "127.0.0.1:15888",
		"--instance-name", "githubpc-local",
	}
	if len(peers) > 0 {
		args = append(args, "--peers", strings.Join(peers, " "))
	}
	proc := exec.Command(etCore(), args...)
	proc.Stdout = io.Discard
	proc.Stderr = io.Discard
	if err := proc.Start(); err != nil {
		fmt.Println("[net] start error:", err)
		return
	}
	etMu.Lock()
	etProc = proc
	etMu.Unlock()
	go proc.Wait()

	for i := 0; i < 30; i++ {
		time.Sleep(3 * time.Second)
		if ip := queryIP(); ip != "" {
			etMu.Lock()
			etIP = ip
			etMu.Unlock()
			fmt.Println("[net] local virtual IP:", ip)
			return
		}
	}
	fmt.Println("[net] easytier started but no virtual IP yet (may need CAP_NET_ADMIN / setcap)")
}

func cliCandidates() []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out,
			filepath.Join(home, "opt", "darling-net", "easytier-cli"),
			filepath.Join(home, "opt", "darling-net", "easytier-cli.exe"),
			etCLI(), etCLI()+".exe")
	}
	if p, err := exec.LookPath("easytier-cli"); err == nil {
		out = append(out, p)
	}
	return out
}

func queryIP() string {
	for _, cli := range cliCandidates() {
		if !fileExists(cli) {
			continue
		}
		out, err := exec.Command(cli, "-p", "127.0.0.1:15888", "node", "info").Output()
		if err != nil {
			continue
		}
		if ip := extractIP(string(out)); ip != "" {
			return ip
		}
	}
	return ""
}

var ipRe = regexp.MustCompile(`(10\.\d{1,3}\.\d{1,3}\.\d{1,3}|172\.(1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3})`)

func extractIP(s string) string {
	return ipRe.FindString(s)
}

func easytierIP() string {
	etMu.RLock()
	ip := etIP
	etMu.RUnlock()
	if ip != "" {
		return ip
	}
	return queryIP()
}

var _ = syscall.Getpid // keep import

// localPeerURI 读取本机公网 IP，生成供 GitHub runner 反向直连打洞的 EasyTier 节点地址
func localPeerURI() string {
	for _, cli := range cliCandidates() {
		if !fileExists(cli) {
			continue
		}
		out, err := exec.Command(cli, "-p", "127.0.0.1:15888", "node", "info").Output()
		if err != nil {
			continue
		}
		re := regexp.MustCompile(`Public IPv4\s*\|\s*(\d{1,3}(?:\.\d{1,3}){3})`)
		m := re.FindStringSubmatch(string(out))
		if len(m) == 2 && m[1] != "" && !strings.HasPrefix(m[1], "10.") &&
			!strings.HasPrefix(m[1], "192.168.") && !strings.HasPrefix(m[1], "172.") {
			return fmt.Sprintf("tcp://%s:11010 udp://%s:11010 quic://%s:11012", m[1], m[1], m[1])
		}
	}
	return ""
}

// connectRunnerPeers 将 GitHub runner 的公网节点地址动态加入本机组网连接器，完成 NAT 打洞直连
func connectRunnerPeers(peerList string) {
	for _, cli := range cliCandidates() {
		if !fileExists(cli) {
			continue
		}
		const portal = "127.0.0.1:15888"
		existingOut, err := exec.Command(cli, "-p", portal, "connector", "list").Output()
		if err != nil {
			continue
		}
		existing := string(existingOut)
		// 清理历史 VM 残留的 runner connector，避免每开一次机累积一批失效公网节点
		keep := map[string]bool{
			"wss://relay.darling02.de5.net/": true,
			"tcp://183.66.27.22:39409":       true,
		}
		for _, u := range strings.Fields(peerList) {
			keep[u] = true
		}
		reURL := regexp.MustCompile(`url:\s*"([^"]+)"`)
		for _, m := range reURL.FindAllStringSubmatch(existing, -1) {
			u := m[1]
			if u == "" || keep[u] {
				continue
			}
			exec.Command(cli, "-p", portal, "connector", "remove", u).Run()
		}
		for _, u := range strings.Fields(peerList) {
			if !strings.Contains(u, "://") || strings.Contains(existing, u) {
				continue
			}
			out, err := exec.Command(cli, "-p", portal, "connector", "add", u).CombinedOutput()
			if err == nil {
				fmt.Println("[net] added runner connector:", u)
			} else {
				fmt.Println("[net] connector add failed:", u, strings.TrimSpace(string(out)))
			}
		}
		return
	}
}
