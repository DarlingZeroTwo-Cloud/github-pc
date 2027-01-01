package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ============ Workflow（开机引擎）自动安装 ============

const workflowPath = ".github/workflows/github-pc.yml"

const workflowYAML = `name: github-pc-vm
on:
  workflow_dispatch:
    inputs:
      os:
        description: '操作系统 linux / windows / macos'
        required: true
        default: 'linux'
      keepalive_minutes:
        description: '保活分钟数'
        required: false
        default: '330'
permissions:
  contents: write
jobs:
  linux:
    if: inputs.os == 'linux'
    runs-on: ubuntu-latest
    timeout-minutes: 355
    steps:
      - uses: actions/checkout@v4
      - name: 安装桌面与 VNC
        run: |
          sudo apt-get update -qq
          sudo apt-get install -y -qq xfce4 xfce4-terminal tigervnc-standalone-server dbus-x11 x11-apps >/dev/null 2>&1
          mkdir -p ~/.vnc
          echo -n 'ghpc8888' | vncpasswd -f > ~/.vnc/passwd
          chmod 600 ~/.vnc/passwd
      - name: 安装 darling-net 组网引擎
        run: |
          mkdir -p /tmp/et
          curl -fsSL -o /tmp/et/et.tar.gz https://github.com/EasyTier/EasyTier/releases/download/v2.7.2/easytier-linux-x86_64-v2.7.2.tar.gz || true
          tar -xzf /tmp/et/et.tar.gz -C /tmp/et || true
          ET_DIR=$(find /tmp/et -maxdepth 1 -type d -name 'easytier*' | head -1)
          if [ -z "$ET_DIR" ]; then echo "EasyTier download failed"; exit 1; fi
          echo "ET_BIN=$ET_DIR/easytier-core" >> $GITHUB_ENV
          echo "ET_CLI=$ET_DIR/easytier-cli" >> $GITHUB_ENV
      - name: 加入 darling-net 免费组网
        run: |
          PEERS=$(curl -fsSL https://terracotta.glavo.site/nodes | python3 -c "
          import json,sys,urllib.request
          nodes=[]
          for item in json.load(sys.stdin):
              u=item.get('url') if isinstance(item,dict) else (item if isinstance(item,str) else '')
              if not u: continue
              try:
                  body=urllib.request.urlopen(u,timeout=10).read().decode()
                  for line in body.splitlines():
                      line=line.strip()
                      if line.startswith(('tcp://','udp://','ws://','wss://')) and '<' not in line: nodes.append(line)
              except Exception: pass
          print(' '.join(list(dict.fromkeys(nodes))[:20]))
          ")
          echo "peers: $PEERS"
          sudo -E $ET_BIN --network-name darling-net --network-secret darling-free-net --dhcp --rpc-portal 127.0.0.1:15888 --peers $PEERS --instance-name githubpc > /tmp/et.log 2>&1 &
          sleep 15
          sudo chmod a+r /tmp/et.log || true
          cat /tmp/et.log | tail -5 || true
      - name: 启动 VNC 桌面
        run: |
          vncserver :1 -localhost no -rfbport 5901 -geometry 1920x1080 -depth 24 -xstartup startxfce4
          sleep 3
      - name: 采集组网 IP 并回写 connection.json
        run: |
          ET_IP=""
          for i in 1 2 3 4 5 6; do
            INFO=$($ET_CLI -p 127.0.0.1:15888 node info 2>/dev/null | head -40) || true
            IP=$(echo "$INFO" | grep -oE '(10\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}|172\.(1[6-9]|2[0-9]|3[01])\.[0-9]{1,3}\.[0-9]{1,3}|192\.168\.[0-9]{1,3}\.[0-9]{1,3})' | head -1)
            if [ -n "$IP" ]; then ET_IP="$IP"; break; fi
            sleep 10
          done
          echo "ET_IP=$ET_IP"
          cat > connection.json <<EOF
          {"os":"linux","protocol":"vnc","host":"$ET_IP","port":5901,"password":"ghpc8888","ready":true,"note":"GitHub PC Linux 虚拟机","started_at":"$(date -u +%FT%TZ)"}
          EOF
          sed -i 's/^          //' connection.json
          git config user.name "github-actions"
          git config user.email "github-actions@github.com"
          git add connection.json
          git commit -m "chore: linux vm connection info" || true
          git push || (git pull --rebase || true && git push) || true
      - name: 保活（虚拟机运行中）
        timeout-minutes: 350
        run: |
          MINUTES=${{ inputs.keepalive_minutes }}
          END=$((SECONDS + MINUTES * 60))
          while [ $SECONDS -lt $END ]; do
            sleep 60
          done

  windows:
    if: inputs.os == 'windows'
    runs-on: windows-latest
    timeout-minutes: 355
    steps:
      - uses: actions/checkout@v4
      - name: 安装 TightVNC 服务端
        shell: pwsh
        run: |
          curl.exe -fsSL -o C:\tools\tightvnc.msi https://www.tightvnc.com/download/2.8.27/tightvnc-2.8.27-gui-setup-64bit.msi
          msiexec /i C:\tools\tightvnc.msi /quiet /norestart SET_ACCEPTINCOMING=1 SET_USEVNC=1 SET_PASSWORD=ghpc8888 ADD_FIREWALL_EXCEPTION=1
          Start-Sleep -Seconds 8
          Get-Service tvnserver* | Format-Table -AutoSize || true
      - name: 安装 darling-net 组网引擎
        shell: pwsh
        run: |
          New-Item -ItemType Directory -Force -Path C:\tools\et | Out-Null
          curl.exe -fsSL -o C:\tools\et\et.zip https://github.com/EasyTier/EasyTier/releases/download/v2.7.2/easytier-windows-x86_64-v2.7.2.zip
          Expand-Archive -Path C:\tools\et\et.zip -DestinationPath C:\tools\et -Force
          $dir = Get-ChildItem C:\tools\et -Directory | Where-Object Name -like 'easytier*' | Select-Object -First 1
          echo "ET_DIR=$($dir.FullName)" | Out-File -Append -Encoding utf8 $env:GITHUB_ENV
      - name: 加入 darling-net 免费组网
        shell: pwsh
        run: |
          $peers = New-Object System.Collections.Generic.List[string]
          try {
            $raw = Invoke-RestMethod -Uri "https://terracotta.glavo.site/nodes"
            foreach ($item in $raw) {
              $u = if ($item.url) { $item.url } else { $item }
              if (-not $u) { continue }
              try {
                $body = (Invoke-WebRequest -Uri $u -UseBasicParsing).Content
                foreach ($line in $body.Split([char]10)) {
                  $t = $line.Trim()
                  if ($t -match '^(tcp|udp|ws|wss)://' -and $t -notmatch '<') { $peers.Add($t) }
                }
              } catch {}
            }
          } catch {}
          $uniq = $peers | Select-Object -Unique | Select-Object -First 20
          Start-Process -FilePath "$($env:ET_DIR)\easytier-core.exe" -ArgumentList @(
            "--network-name","darling-net","--network-secret","darling-free-net",
            "--dhcp","--rpc-portal","127.0.0.1:15888","--instance-name","githubpc",
            "--peers", ($uniq -join " ")) -WindowStyle Hidden
          Start-Sleep -Seconds 15
      - name: 采集组网 IP 并回写 connection.json
        shell: pwsh
        run: |
          $etIp = ""
          for ($i=0; $i -lt 6; $i++) {
            try {
              $info = (& "$($env:ET_DIR)\easytier-cli.exe" -p 127.0.0.1:15888 node info 2>$null | Out-String)
              if ($info -match '(10\.\d{1,3}\.\d{1,3}\.\d{1,3}|172\.(1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3})') { $etIp = $Matches[0]; break }
            } catch {}
            Start-Sleep -Seconds 10
          }
          Write-Host "ET_IP=$etIp"
          $obj = @{ os="windows"; protocol="vnc"; host=$etIp; port=5900; password="ghpc8888"; ready=$true;
                    note="GitHub PC Windows 虚拟机"; started_at=(Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ") }
          $obj | ConvertTo-Json | Out-File -Encoding utf8 connection.json
          git config user.name "github-actions"
          git config user.email "github-actions@github.com"
          git add connection.json
          git commit -m "chore: windows vm connection info" || true
          git push 2>$null; if ($LASTEXITCODE -ne 0) { git pull --rebase 2>$null; git push 2>$null }
      - name: 保活（虚拟机运行中）
        shell: pwsh
        timeout-minutes: 350
        run: |
          $minutes = [int]'${{ inputs.keepalive_minutes }}'
          Start-Sleep -Seconds ($minutes * 60)

  macos:
    if: inputs.os == 'macos'
    runs-on: macos-latest
    timeout-minutes: 355
    steps:
      - uses: actions/checkout@v4
      - name: 开启 macOS 屏幕共享 (VNC)
        run: |
          sudo /System/Library/CoreServices/RemoteManagement/ARDAgent.app/Contents/Resources/kickstart \
            -activate -configure -access -on \
            -clientopts -setvnclegacy -vnclegacy yes \
            -clientopts -setvncpw -vncpw ghpc8888 \
            -restart -agent -priv
          sudo /System/Library/CoreServices/RemoteManagement/ARDAgent.app/Contents/Resources/kickstart -agent -restart
          sleep 3
      - name: 安装 darling-net 组网引擎
        run: |
          mkdir -p /tmp/et
          curl -fsSL -o /tmp/et/et.zip https://github.com/EasyTier/EasyTier/releases/download/v2.7.2/easytier-macos-x86_64-v2.7.2.zip || \
          curl -fsSL -o /tmp/et/et.zip https://github.com/EasyTier/EasyTier/releases/download/v2.7.2/easytier-macos-aarch64-v2.7.2.zip
          cd /tmp/et && unzip -o et.zip
          ET_DIR=$(find /tmp/et -maxdepth 1 -type d -name 'easytier*' | head -1)
          echo "ET_BIN=$ET_DIR/easytier-core" >> $GITHUB_ENV
          echo "ET_CLI=$ET_DIR/easytier-cli" >> $GITHUB_ENV
      - name: 加入 darling-net 免费组网
        run: |
          PEERS=$(curl -fsSL https://terracotta.glavo.site/nodes | python3 -c "
          import json,sys,urllib.request
          nodes=[]
          for item in json.load(sys.stdin):
              u=item.get('url') if isinstance(item,dict) else (item if isinstance(item,str) else '')
              if not u: continue
              try:
                  body=urllib.request.urlopen(u,timeout=10).read().decode()
                  for line in body.splitlines():
                      line=line.strip()
                      if line.startswith(('tcp://','udp://','ws://','wss://')) and '<' not in line: nodes.append(line)
              except Exception: pass
          print(' '.join(list(dict.fromkeys(nodes))[:20]))
          ")
          echo "peers: $PEERS"
          sudo -E $ET_BIN --network-name darling-net --network-secret darling-free-net --dhcp --rpc-portal 127.0.0.1:15888 --peers $PEERS --instance-name githubpc > /tmp/et.log 2>&1 &
          sleep 15
      - name: 采集组网 IP 并回写 connection.json
        run: |
          ET_IP=""
          for i in 1 2 3 4 5 6; do
            INFO=$($ET_CLI -p 127.0.0.1:15888 node info 2>/dev/null | head -40) || true
            IP=$(echo "$INFO" | grep -oE '(10\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}|172\.(1[6-9]|2[0-9]|3[01])\.[0-9]{1,3}\.[0-9]{1,3}|192\.168\.[0-9]{1,3}\.[0-9]{1,3})' | head -1)
            if [ -n "$IP" ]; then ET_IP="$IP"; break; fi
            sleep 10
          done
          echo "ET_IP=$ET_IP"
          cat > connection.json <<EOF
          {"os":"macos","protocol":"vnc","host":"$ET_IP","port":5900,"password":"ghpc8888","ready":true,"note":"GitHub PC macOS 虚拟机","started_at":"$(date -u +%FT%TZ)"}
          EOF
          sed -i '' 's/^          //' connection.json || sed -i 's/^          //' connection.json
          git config user.name "github-actions"
          git config user.email "github-actions@github.com"
          git add connection.json
          git commit -m "chore: macos vm connection info" || true
          git push || (git pull --rebase || true && git push) || true
      - name: 保活（虚拟机运行中）
        timeout-minutes: 350
        run: |
          MINUTES=${{ inputs.keepalive_minutes }}
          END=$((SECONDS + MINUTES * 60))
          while [ $SECONDS -lt $END ]; do
            sleep 60
          done
`

func ensureWorkflow(token, owner, repo string) error {
	// 检查是否已存在
	url := fmt.Sprintf("https://api.github.com/repos/%s/%s/contents/%s?ref=main", owner, repo, workflowPath)
	data, code, err := gh("GET", url, token, nil)
	if err == nil && code == 200 {
		var f struct{ Sha string `json:"sha"` }
		json.Unmarshal(data, &f)
		// 已存在则直接更新（保证版本最新）
		return putWorkflow(token, owner, repo, f.Sha)
	}
	if code == 404 {
		return putWorkflow(token, owner, repo, "")
	}
	return fmt.Errorf("HTTP %d", code)
}

func putWorkflow(token, owner, repo, sha string) error {
	body := map[string]any{
		"message": "chore: install github-pc vm engine",
		"content": base64.StdEncoding.EncodeToString([]byte(workflowYAML)),
	}
	if sha != "" {
		body["sha"] = sha
	}
	_, code, err := gh("PUT", fmt.Sprintf("https://api.github.com/repos/%s/%s/contents/%s",
		owner, repo, workflowPath), token, body)
	if err != nil || code >= 300 {
		return fmt.Errorf("上传 workflow 失败 HTTP %d", code)
	}
	return nil
}

// ============ 运行状态轮询 ============

func pollRun(run *VMRun) {
	ownerRepo := run.Owner + "/" + run.Repo
	setPhase := func(phase, text string) {
		run.Phase = phase
		run.PhaseText = text
	}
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
		// 找到最近一次 workflow_dispatch run
		data, code, err := gh("GET", fmt.Sprintf(
			"https://api.github.com/repos/%s/actions/runs?event=workflow_dispatch&per_page=1", ownerRepo), token, nil)
		if err == nil && code == 200 {
			var runs struct {
				WorkflowRuns []struct {
					ID         int64  `json:"id"`
					Status     string `json:"status"`
					Conclusion string `json:"conclusion"`
				} `json:"workflow_runs"`
			}
			if json.Unmarshal(data, &runs) == nil && len(runs.WorkflowRuns) > 0 {
				rr := runs.WorkflowRuns[0]
				if rr.ID != run.RunID {
					run.RunID = rr.ID
				}
				switch rr.Status {
				case "queued":
					setPhase("applying", "正在向 GitHub 申请虚拟机（排队中）…")
				case "in_progress":
					if run.Conn == nil {
						// 看 connection.json 是否就绪
						if conn := fetchConn(token, ownerRepo); conn != nil {
							run.Conn = conn
							setPhase("ready", "虚拟机已就绪")
						} else {
							setPhase("booting", "虚拟机开机中（安装桌面与组网）…")
						}
					} else {
						setPhase("ready", "虚拟机已就绪")
					}
				case "completed":
					if rr.Conclusion == "cancelled" {
						setPhase("stopped", "虚拟机已关闭")
					} else {
						setPhase("ended", "本次保活时间已用完，虚拟机已自动回收")
					}
					return
				}
			}
		}
		// ready 阶段也定期刷新 connection（IP 可能重连变化）
		if run.Phase == "ready" {
			if conn := fetchConn(token, ownerRepo); conn != nil {
				run.Conn = conn
			}
		}
		time.Sleep(8 * time.Second)
	}
}

func fetchConn(token, ownerRepo string) *ConnInfo {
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
	content = bytes.TrimPrefix(content, []byte("\xef\xbb\xbf")) // 去 BOM
	var full struct {
		Host     string `json:"host"`
		Port     int    `json:"port"`
		Password string `json:"password"`
		Ready    bool   `json:"ready"`
	}
	if json.Unmarshal(content, &full) != nil || full.Host == "" || !full.Ready {
		return nil
	}
	return &ConnInfo{Host: full.Host, Port: full.Port, Password: full.Password}
}

func getToken() string {
	state.mu.RLock()
	defer state.mu.RUnlock()
	return state.token
}

// 供 fetchConn 使用的原始内容读取（调试用）
func debugFetch(url, token string) (string, int) {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "GitHubPC/1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), resp.StatusCode
}

var _ = strings.TrimSpace // keep import
