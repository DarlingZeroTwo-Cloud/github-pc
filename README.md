# GitHub PC

填入 GitHub Key，一键申请一台 GitHub 云虚拟机（Linux / Windows / macOS），内置 darling-net 组网与远程桌面，零配置开箱即用。

## 架构

```
┌───────────────────────────  GitHub PC (Flutter 桌面应用)  ───────────────────────────┐
│                                                                                     │
│  登录页  ──▶  仓库页（选仓库 / 创建仓库 / 选系统） ──▶  桌面页（大屏幕 + 全屏远程桌面）  │
│       蓝色「获取 KEY」直达 GitHub 令牌页                    状态进度 · 保活倒计时        │
└───────────────┬─────────────────────────────────────────────────┬───────────────────┘
                │ HTTP 127.0.0.1:7788                             │ RFB/VNC 组网直连
┌───────────────▼───────────────┐                  ┌──────────────▼──────────────────┐
│  Go 后端 (github-pc-backend)   │                  │  GitHub Actions 云虚拟机         │
│  · GitHub API（仓库/开机/状态） │   workflow_dispatch │  · Linux: xfce4 + TigerVNC   │
│  · 自动安装开机引擎 workflow    │ ───────────────▶ │  · Windows: TightVNC            │
│  · EasyTier 内置组网管理       │                  │  · macOS: ARD 屏幕共享          │
│  · 保活计时 / 关机             │                  │  · darling-net 组网 + 5900/5901 │
└───────────────────────────────┘                  └─────────────────────────────────┘
```

- **组网**：两端自动运行 [darling-net](https://github.com/DarlingZeroTwo-Cloud/darling-net) 内核（EasyTier），自动接入 HMCL 官方免费中继节点，P2P 打洞互通，无需公网 IP、无需手动组网。
- **远程桌面**：应用内置纯 Dart 实现的 VNC 客户端（flutter_rfb），无任何外部依赖，画面直接渲染在应用内的黑色屏幕区，支持全屏与缩放。
- **虚拟机**：GitHub Actions 托管 runner（Linux 4C16G / Windows 4C16G / macOS），单次最长保活 5.5 小时，到期自动回收，可随时手动关机。

## 使用

1. 启动 GitHub PC
2. 填入 GitHub Key（旁边「获取 KEY」一键直达 GitHub 令牌页，勾选 `repo` + `workflow` 权限）
3. 登录后选择已有仓库，或点「创建仓库」新建一个
4. 点「开机」，选择系统（Linux / Windows / macOS）与保活时长
5. 等待屏幕区显示进度：申请中 → 开机中 → 组网中 → 就绪，随后远程桌面出现在屏幕里
6. 点底部「全屏」按钮全屏操作；顶部可随时查看保活剩余时间或一键关机

## 目录结构

```
backend/    Go 后端：GitHub API + EasyTier 组网 + VM 生命周期
app/        Flutter 桌面应用（Linux 版）
workflows/  开机引擎 workflow 副本（后端内嵌同款，自动安装到用户仓库）
dist/       本地构建产物（GitHubPC/ 目录 + 桌面快捷方式）
```

## 构建

```bash
cd backend && go build -ldflags "-s -w" -o ../dist/GitHubPC/bin/github-pc-backend .
cd app && flutter build linux --release
cp -r app/build/linux/x64/release/bundle dist/GitHubPC
```
