# GitHub PC

填入 GitHub Key，一键申请一台 GitHub 云虚拟机（Linux / Windows / macOS），内置 darling-net 组网与远程桌面，零配置开箱即用。

## 架构

```
┌───────────────────────────  GitHub PC (Flutter 桌面应用)  ───────────────────────────┐
│  登录页（蓝色「获取 KEY」） ──▶ 双栏主界面：左侧仓库列表/创建，右侧黑色屏幕区             │
│       申请进度时间线 · 保活倒计时 · 全部错误汇总/一键复制 · 全屏 · 一键诊断              │
└───────────────┬─────────────────────────────────────────────────┬───────────────────┘
                │ HTTP 127.0.0.1:7788                             │ RFB/VNC 组网直连
┌───────────────▼───────────────┐                  ┌──────────────▼──────────────────┐
│  Go 后端 (github-pc-backend)   │                  │  GitHub Actions 云虚拟机         │
│  · GitHub API（仓库/开机/状态） │   workflow_dispatch │  · Linux: xfce4 + TigerVNC   │
│  · 异步开机 + 全链路错误收集    │ ───────────────▶ │  · Windows: TightVNC            │
│  · 自动安装开机引擎 workflow    │                  │  · macOS: ARD 屏幕共享          │
│  · darling-net 组网 + 诊断      │                  │  · EasyTier 组网 + 5900/5901    │
└───────────────────────────────┘                  └─────────────────────────────────┘
```

- **开机体验**：点击「开机」后请求立即返回（约 20ms），界面马上进入黑色屏幕区的进度时间线（申请中 → 开机中 → 组网中 → 就绪）；任何失败都会一次性收集 GitHub 原始错误、失败步骤、失败日志尾部、运行记录链接和后端日志，支持一键复制。
- **组网**：本机与 GitHub 虚拟机通过 [darling-net](https://github.com/DarlingZeroTwo-Cloud/darling-net) 控制面动态获取同一张虚拟网络的凭据（以 GitHub Actions Secrets 加密保存，不写入公开仓库），同时自动接入专用中继与 Cloudflare WSS 免费中继，并交换两端公网地址尝试 NAT 直连打洞；跨境链路自动择优互通，无需公网 IP、无需手动组网。后端重启后会自动恢复仍在保活中的桌面。
- **远程桌面**：应用内置纯 Dart VNC 客户端（flutter_rfb），无任何外部依赖，画面直接渲染在黑色屏幕区内，支持全屏、缩放与键鼠操作。
- **虚拟机**：GitHub Actions 托管 runner（Linux 4C16G / Windows 4C16G / macOS），单次最长保活 5.5 小时，到期自动回收，可随时手动关机。

## 使用

1. 启动 GitHub PC（桌面快捷方式或 `dist/GitHubPC/github_pc`）
2. 填入 GitHub Key（旁边「获取 KEY」一键直达 GitHub 令牌页，勾选 `repo` + `workflow` 权限）
3. 登录后选择已有仓库，或点「创建仓库」新建一个公开仓库
4. 选择系统（Linux / Windows / macOS）与保活时长，点「开机」
5. 等待屏幕区显示进度：申请中 → 开机中 → 组网中 → 就绪，随后远程桌面出现在屏幕里
6. 点底部「全屏」按钮全屏操作；顶部可随时查看保活剩余时间或一键关机
7. 有问题时点顶部「一键诊断」查看全链路检查报告，或点「查看并复制全部错误」反馈

## 目录结构

```
backend/    Go 后端：GitHub API + darling-net/EasyTier 组网 + VM 生命周期 + 诊断
app/        Flutter 桌面应用（Linux 版）
workflows/  开机引擎 workflow 副本（backend/workflow.go 内嵌同款，自动安装到用户仓库）
dist/       本地构建产物（GitHubPC/ 目录 + 桌面快捷方式）
```

## 构建

```bash
# Go 后端
cd backend && go build -ldflags "-s -w" -o ../dist/GitHubPC/bin/github-pc-backend .

# Flutter Linux Release（需要 GTK3 开发头文件）
cd app
export PKG_CONFIG_PATH="<env>/lib/pkgconfig"
export CPATH="$(pkg-config --cflags gtk+-3.0 | tr ' ' '\n' | grep '^-I' | sed 's/^-I//' | paste -sd: -)"
flutter build linux --release
cp -a build/linux/x64/release/bundle/. ../dist/GitHubPC/
```

后端启动后监听 `127.0.0.1:7788`；桌面应用启动时会自动探测并拉起同目录下的 `bin/github-pc-backend`。
