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
          $netName = 'darling-net'
          $netSecret = 'darling-free-net'
          $peers = @('wss://easytier-web-example.zkf.workers.dev','tcp://public.easytier.cn:11010')
          if ('${{ secrets.DARLING_NET_TOKEN }}' -and '${{ secrets.DARLING_NET_NETWORK_ID }}') {
            $headers = @{ Authorization = 'Bearer ${{ secrets.DARLING_NET_TOKEN }}' }
            $cfg = Invoke-RestMethod -Method Post -Uri "https://net.darling02.de5.net/api/networks/${{ secrets.DARLING_NET_NETWORK_ID }}/join" -Headers $headers -ContentType 'application/json' -Body (@{ node_name = "github-pc-win-${{ github.run_id }}" } | ConvertTo-Json)
            $netName = $cfg.network_name
            $netSecret = $cfg.network_secret
            $peers = @($cfg.relay_nodes)
          }
          $peers += 'wss://relay.darling02.de5.net'
          if ('${{ inputs.local_peer }}') { $peers += ('${{ inputs.local_peer }}' -split ' ') }
          Write-Host "peers: $($peers -join ' ')"
          Start-Process -FilePath "$($env:ET_DIR)\easytier-core.exe" -ArgumentList @(
            "--network-name",$netName,"--network-secret",$netSecret,
            "--dhcp","--rpc-portal","127.0.0.1:15888","--instance-name","githubpc",
            "--peers", ($peers -join " ")) -WindowStyle Hidden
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
          $runnerIp = (Invoke-WebRequest -Uri "https://api.ipify.org" -UseBasicParsing -TimeoutSec 8).Content.Trim()
          $runnerPeer = if ($runnerIp) { "tcp://" + $runnerIp + ":11010 udp://" + $runnerIp + ":11010 quic://" + $runnerIp + ":11012" } else { "" }
          Write-Host "ET_IP=$etIp RUNNER_PEER=$runnerPeer"
          $obj = @{ os="windows"; protocol="vnc"; host=$etIp; port=5900; password="ghpc8888"; ready=$true; runner_peer=$runnerPeer;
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
