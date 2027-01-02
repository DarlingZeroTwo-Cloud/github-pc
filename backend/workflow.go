package main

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
      local_peer:
        description: '本机 EasyTier 直连地址（可选，用于跨境 P2P 打洞）'
        required: false
        default: ''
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
          for attempt in 1 2 3 4; do
            echo "apt attempt $attempt"
            sudo timeout 180 apt-get update -qq -o Acquire::http::Timeout=20 -o Acquire::Retries=3 && \
            sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq -o Acquire::http::Timeout=25 \
              xfce4 xfce4-terminal tigervnc-standalone-server dbus-x11 x11-apps libpulse0 libxkbcommon-x11-0 && break
            echo "apt attempt $attempt failed, retry"
            sleep 8
          done
          mkdir -p ~/.vnc
          echo -n 'ghpc8888' | vncpasswd -f > ~/.vnc/passwd
          chmod 600 ~/.vnc/passwd
      - name: 安装 darling-net 组网引擎
        run: |
          mkdir -p /tmp/et
          curl -fsSL -o /tmp/et/et.zip https://github.com/EasyTier/EasyTier/releases/download/v2.7.2/easytier-linux-x86_64-v2.7.2.zip
          cd /tmp/et && unzip -o et.zip
          ET_DIR=$(find /tmp/et -maxdepth 1 -type d -name 'easytier*' | head -1)
          if [ -z "$ET_DIR" ]; then echo "EasyTier download failed"; exit 1; fi
          echo "ET_BIN=$ET_DIR/easytier-core" >> $GITHUB_ENV
          echo "ET_CLI=$ET_DIR/easytier-cli" >> $GITHUB_ENV
      - name: 加入 darling-net 免费组网
        run: |
          if [ -n '${{ secrets.DARLING_NET_TOKEN }}' ] && [ -n '${{ secrets.DARLING_NET_NETWORK_ID }}' ]; then
            curl -fsSL -X POST \
              -H "Authorization: Bearer ${{ secrets.DARLING_NET_TOKEN }}" \
              -H "Content-Type: application/json" \
              -d "{\"node_name\":\"github-pc-linux-${{ github.run_id }}\"}" \
              "https://net.darling02.de5.net/api/networks/${{ secrets.DARLING_NET_NETWORK_ID }}/join" > /tmp/dn.json
            NET_NAME=$(python3 -c "import json;print(json.load(open('/tmp/dn.json'))['network_name'])")
            NET_SECRET=$(python3 -c "import json;print(json.load(open('/tmp/dn.json'))['network_secret'])")
            PEERS=$(python3 -c "import json;print(' '.join(json.load(open('/tmp/dn.json')).get('relay_nodes') or []))")
            rm -f /tmp/dn.json
          else
            NET_NAME="darling-net"
            NET_SECRET="darling-free-net"
            PEERS="wss://easytier-web-example.zkf.workers.dev tcp://public.easytier.cn:11010"
          fi
          PEERS="$PEERS wss://relay.darling02.de5.net"
          if [ -n '${{ inputs.local_peer }}' ]; then PEERS="$PEERS ${{ inputs.local_peer }}"; fi
          echo "peers: $PEERS"
          sudo -E $ET_BIN --network-name "$NET_NAME" --network-secret "$NET_SECRET" \
            --dhcp --rpc-portal 127.0.0.1:15888 --peers $PEERS --instance-name githubpc > /tmp/et.log 2>&1 &
          sleep 15
          sudo chmod a+r /tmp/et.log || true
          cat /tmp/et.log | tail -8 || true
      - name: 启动桌面、CrossDesk 被控端、回写连接信息并保活
        timeout-minutes: 350
        run: |
          # 下载 CrossDesk 与解包
          curl -fSL -m 180 -o /tmp/cd.deb "https://github.com/kunkundi/crossdesk/releases/download/v1.7.14-1-20261228/crossdesk-linux-amd64-v1.7.14-1-20261228.deb"
          dpkg-deb -x /tmp/cd.deb /tmp/cdx
          export LD_LIBRARY_PATH=/tmp/cdx/usr/lib/crossdesk
          BIN=/tmp/cdx/usr/lib/crossdesk/crossdesk-bin
          # VNC + Xfce 桌面（与 CrossDesk 同 step，确保窗口管理器就绪）
          mkdir -p ~/.vnc
          echo -n 'ghpc8888' | vncpasswd -f > ~/.vnc/passwd
          chmod 600 ~/.vnc/passwd
          vncserver :1 -localhost no -rfbport 5901 -geometry 1920x1080 -depth 24 -xstartup startxfce4
          sleep 8
          # 启动 CrossDesk headless（复刻已验证成功的启动序列）
          nohup setsid bash -c '( while true; do sleep 60; done ) | DISPLAY=:1 XAUTHORITY="$HOME/.Xauthority" "$1" --headless --headless-display :1' _ "$BIN" > /tmp/cd.log 2>&1 < /dev/null &
          sleep 15
          echo "=== headless ps ==="; ps aux | grep crossdesk-bin | grep -v grep | head -3 || true
          echo "=== cd.log early ==="; cat /tmp/cd.log || true
          CD_ID=""
          for i in 1 2 3 4 5 6 7 8 9 10 11 12; do
            ST=$($BIN --device-status 2>/dev/null)
            echo "cd-status[$i]=$ST"
            CD_ID=$(echo "$ST" | python3 -c "import json,sys;d=json.load(sys.stdin);print(d.get('data',{}).get('device_id',''))" 2>/dev/null || true)
            if echo "$ST" | grep -q '"online":true' && [ -n "$CD_ID" ]; then break; fi
            sleep 5
          done
          echo "=== cd.log ==="; tail -15 /tmp/cd.log || true
          printf 'ghpc66\n' | $BIN --device-set-password || true

          ET_IP=""
          for i in 1 2 3 4 5 6; do
            INFO=$($ET_CLI -p 127.0.0.1:15888 node info 2>/dev/null | head -40) || true
            IP=$(echo "$INFO" | grep -oE '(10\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}|172\.(1[6-9]|2[0-9]|3[01])\.[0-9]{1,3}\.[0-9]{1,3}|192\.168\.[0-9]{1,3}\.[0-9]{1,3})' | head -1)
            if [ -n "$IP" ]; then ET_IP="$IP"; break; fi
            sleep 10
          done
          RUNNER_IP=$(curl -fsSL --max-time 8 https://api.ipify.org || true)
          RUNNER_PEER=""
          if [ -n "$RUNNER_IP" ]; then RUNNER_PEER="tcp://$RUNNER_IP:11010 udp://$RUNNER_IP:11010 quic://$RUNNER_IP:11012"; fi
          echo "ET_IP=$ET_IP RUNNER_PEER=$RUNNER_PEER CD_ID=$CD_ID"
          cat > connection.json <<EOF
          {"os":"linux","protocol":"crossdesk","host":"$ET_IP","port":5901,"password":"ghpc8888","crossdesk_id":"$CD_ID","crossdesk_password":"ghpc66","ready":true,"runner_peer":"$RUNNER_PEER","note":"GitHub PC Linux 虚拟机","started_at":"$(date -u +%FT%TZ)"}
          EOF
          sed -i 's/^          //' connection.json
          git config user.name "github-actions"
          git config user.email "github-actions@github.com"
          git add connection.json
          git commit -m "chore: linux vm connection info" || true
          git push || (git pull --rebase || true && git push) || true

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
      - name: 安装 Tailscale 并加入 tailnet
        shell: pwsh
        run: |
          curl.exe -fsSL -o C:\tools\ts.msi https://pkgs.tailscale.com/stable/tailscale-setup-1.106.6-amd64.msi
          Start-Process msiexec.exe -ArgumentList '/i','C:\tools\ts.msi','/quiet','/norestart' -Wait
          $TS = 'C:\Program Files\Tailscale\tailscale.exe'
          & $TS up --auth-key="${{ secrets.TS_AUTHKEY }}" --hostname=ghpc-win --advertise-tags=tag:ghpc
          Start-Sleep -Seconds 5
          $ip = (& $TS ip -4).Trim()
          echo "TS_IP=$ip"
          echo "TS_IP=$ip" | Out-File -Append -Encoding utf8 $env:GITHUB_ENV
      - name: 启用 RDP 与设置密码
        shell: pwsh
        run: |
          Set-Service -Name TermService -StartupType Automatic
          Start-Service -Name TermService
          Set-ItemProperty -Path 'HKLM:\System\CurrentControlSet\Control\Terminal Server' -Name 'fDenyTSConnections' -Value 0
          Enable-NetFirewallRule -DisplayGroup 'Remote Desktop' -ErrorAction SilentlyContinue
          netsh advfirewall firewall add rule name="Allow RDP 3389" dir=in action=allow protocol=TCP localport=3389 | Out-Null
          net user runneradmin "Ghpc@2027"
          Test-NetConnection -ComputerName 127.0.0.1 -Port 3389 | Select-Object TcpTestSucceeded
      - name: 回写 connection.json 并保活
        shell: pwsh
        run: |
          $obj = @{ os="windows"; protocol="rdp"; host=$env:TS_IP; port=3389; username="runneradmin"; password="Ghpc@2027"; ready=$true;
                   note="GitHub PC Windows 虚拟机（Tailscale + RDP）"; started_at=(Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ") }
          $obj | ConvertTo-Json | Out-File -Encoding utf8 connection.json
          git config user.name "github-actions"
          git config user.email "github-actions@github.com"
          git add connection.json
          git commit -m "chore: windows vm connection info" || true
          git push 2>$null; if ($LASTEXITCODE -ne 0) { git pull --rebase 2>$null; git push 2>$null }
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
          if [ -n '${{ secrets.DARLING_NET_TOKEN }}' ] && [ -n '${{ secrets.DARLING_NET_NETWORK_ID }}' ]; then
            curl -fsSL -X POST \
              -H "Authorization: Bearer ${{ secrets.DARLING_NET_TOKEN }}" \
              -H "Content-Type: application/json" \
              -d "{\"node_name\":\"github-pc-mac-${{ github.run_id }}\"}" \
              "https://net.darling02.de5.net/api/networks/${{ secrets.DARLING_NET_NETWORK_ID }}/join" > /tmp/dn.json
            NET_NAME=$(python3 -c "import json;print(json.load(open('/tmp/dn.json'))['network_name'])")
            NET_SECRET=$(python3 -c "import json;print(json.load(open('/tmp/dn.json'))['network_secret'])")
            PEERS=$(python3 -c "import json;print(' '.join(json.load(open('/tmp/dn.json')).get('relay_nodes') or []))")
            rm -f /tmp/dn.json
          else
            NET_NAME="darling-net"
            NET_SECRET="darling-free-net"
            PEERS="wss://easytier-web-example.zkf.workers.dev tcp://public.easytier.cn:11010"
          fi
          PEERS="$PEERS wss://relay.darling02.de5.net"
          if [ -n '${{ inputs.local_peer }}' ]; then PEERS="$PEERS ${{ inputs.local_peer }}"; fi
          echo "peers: $PEERS"
          sudo -E $ET_BIN --network-name "$NET_NAME" --network-secret "$NET_SECRET" \
            --dhcp --rpc-portal 127.0.0.1:15888 --peers $PEERS --instance-name githubpc > /tmp/et.log 2>&1 &
          sleep 15
          sudo chmod a+r /tmp/et.log || true
          cat /tmp/et.log | tail -8 || true
      - name: 采集组网 IP 并回写 connection.json
        run: |
          ET_IP=""
          for i in 1 2 3 4 5 6; do
            INFO=$($ET_CLI -p 127.0.0.1:15888 node info 2>/dev/null | head -40) || true
            IP=$(echo "$INFO" | grep -oE '(10\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}|172\.(1[6-9]|2[0-9]|3[01])\.[0-9]{1,3}\.[0-9]{1,3}|192\.168\.[0-9]{1,3}\.[0-9]{1,3})' | head -1)
            if [ -n "$IP" ]; then ET_IP="$IP"; break; fi
            sleep 10
          done
          RUNNER_IP=$(curl -fsSL --max-time 8 https://api.ipify.org || true)
          RUNNER_PEER=""
          if [ -n "$RUNNER_IP" ]; then RUNNER_PEER="tcp://$RUNNER_IP:11010 udp://$RUNNER_IP:11010 quic://$RUNNER_IP:11012"; fi
          echo "ET_IP=$ET_IP RUNNER_PEER=$RUNNER_PEER"
          cat > connection.json <<EOF
          {"os":"macos","protocol":"vnc","host":"$ET_IP","port":5900,"password":"ghpc8888","ready":true,"runner_peer":"$RUNNER_PEER","note":"GitHub PC macOS 虚拟机","started_at":"$(date -u +%FT%TZ)"}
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
