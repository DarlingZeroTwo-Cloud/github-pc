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
	var err error
	switch runtime.GOOS {
	case "linux":
		url = fmt.Sprintf("https://github.com/EasyTier/EasyTier/releases/download/v%s/easytier-linux-%s-v%s.tar.gz", etVersion, arch, etVersion)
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
	if strings.HasSuffix(url, ".tar.gz") {
		err = extractTarGz(archive, dataDir())
	} else {
		err = extractZip(archive, dataDir())
	}
	if err != nil {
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
		var obj struct{ URL string `json:"url"` }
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

func ensureNetwork() {
	etMu.Lock()
	defer etMu.Unlock()
	if etProc != nil && etIP != "" {
		return
	}
	if err := ensureEasyTier(); err != nil {
		fmt.Println("[net]", err)
		return
	}
	peers := fetchPeers()
	fmt.Printf("[net] got %d free relay peers\n", len(peers))

	args := []string{
		"--network-name", etNetworkName,
		"--network-secret", etNetworkSecret,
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
	// easytier 需要 CAP_NET_ADMIN 才能建 tun；失败时仍可仅作 rpc 探测
	if err := proc.Start(); err != nil {
		fmt.Println("[net] start error:", err)
		return
	}
	etProc = proc
	go func() {
		proc.Wait()
	}()

	// 轮询虚拟 IP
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

func queryIP() string {
	if runtime.GOOS == "windows" {
		etCli := etCLI() + ".exe"
		if !fileExists(etCli) {
			return ""
		}
		out, err := exec.Command(etCli, "-p", "127.0.0.1:15888", "node", "info").Output()
		if err != nil {
			return ""
		}
		return extractIP(string(out))
	}
	if !fileExists(etCLI()) {
		return ""
	}
	out, err := exec.Command(etCLI(), "-p", "127.0.0.1:15888", "node", "info").Output()
	if err != nil {
		return ""
	}
	return extractIP(string(out))
}

var ipRe = regexp.MustCompile(`(10\.\d{1,3}\.\d{1,3}\.\d{1,3}|172\.(1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3})`)

func extractIP(s string) string {
	m := ipRe.FindString(s)
	return m
}

func easytierIP() string {
	etMu.RLock()
	ip := etIP
	etMu.RUnlock()
	if ip != "" {
		return ip
	}
	etMu.Lock()
	defer etMu.Unlock()
	if etProc == nil {
		return ""
	}
	return queryIP()
}

var _ = syscall.Getpid // keep import
