import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_rfb/flutter_rfb.dart';
import 'package:window_manager/window_manager.dart';

import '../services/backend.dart';

/// 主界面：大屏幕（远程桌面） + 状态进度 + 保活时间 + 全屏。
class DesktopPage extends StatefulWidget {
  final String repo;
  final String os;
  const DesktopPage({super.key, required this.repo, required this.os});

  @override
  State<DesktopPage> createState() => _DesktopPageState();
}

class _DesktopPageState extends State<DesktopPage> with WindowListener {
  Map<String, dynamic>? _status;
  Timer? _timer;
  bool _fullscreen = false;
  bool _closing = false;
  final _wm = windowManager;

  @override
  void initState() {
    super.initState();
    _wm.addListener(this);
    _poll();
    _timer = Timer.periodic(const Duration(seconds: 5), (_) => _poll());
  }

  @override
  void dispose() {
    _wm.removeListener(this);
    _timer?.cancel();
    super.dispose();
  }

  Future<void> _poll() async {
    try {
      final s = await Backend.instance.vmStatus(widget.repo);
      if (!mounted) return;
      setState(() => _status = s);
    } catch (_) {}
  }

  Future<void> _toggleFullscreen() async {
    final next = !_fullscreen;
    await _wm.setFullScreen(next);
    setState(() => _fullscreen = next);
  }

  Future<void> _stopVM() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('关闭虚拟机'),
        content: const Text('将立即取消 GitHub Actions 运行并回收虚拟机，未保存的数据会丢失。'),
        actions: [
          TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('取消')),
          FilledButton(
              style: FilledButton.styleFrom(backgroundColor: const Color(0xFFEF4444)),
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('确认关闭')),
        ],
      ),
    );
    if (ok != true) return;
    setState(() => _closing = true);
    try {
      await Backend.instance.stopVM(widget.repo);
    } catch (_) {}
    _poll();
  }

  String get _phase => (_status?['phase'] ?? 'applying') as String;
  String get _phaseText {
    final s = _status;
    if (s == null) return '正在连接后台…';
    return (s['phase_text'] ?? '准备中…') as String;
  }

  bool get _ready => _phase == 'ready';
  Map<String, dynamic>? get _conn => _status?['conn'] as Map<String, dynamic>?;

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: Column(
        children: [
          if (!_fullscreen) _header(),
          Expanded(child: _screenArea()),
          if (!_fullscreen) _footer(),
        ],
      ),
    );
  }

  // ---------- 顶部状态条 ----------
  Widget _header() {
    final remaining = (_status?['keepalive_remaining_min'] ?? 0) as int;
    final total = (_status?['keepalive_total_min'] ?? 1) as int;
    final osName = {'linux': 'Linux', 'windows': 'Windows', 'macos': 'macOS'}[widget.os] ?? widget.os;
    final phaseColor = switch (_phase) {
      'ready' => const Color(0xFF22C55E),
      'stopped' || 'ended' || 'error' => const Color(0xFFEF4444),
      _ => const Color(0xFFF59E0B),
    };
    return Container(
      padding: const EdgeInsets.fromLTRB(16, 10, 16, 10),
      decoration: BoxDecoration(
        color: const Color(0xFF111827),
        border: Border(bottom: BorderSide(color: Colors.white.withOpacity(0.06))),
      ),
      child: Row(
        children: [
          IconButton(
            tooltip: '返回仓库列表',
            onPressed: () => Navigator.pop(context),
            icon: const Icon(Icons.arrow_back, size: 20),
          ),
          const SizedBox(width: 6),
          // 状态指示灯 + 阶段文字
          _phase == 'ready'
              ? const Icon(Icons.check_circle, color: Color(0xFF22C55E), size: 20)
              : SizedBox(
                  width: 18,
                  height: 18,
                  child: CircularProgressIndicator(
                      strokeWidth: 2.2, color: phaseColor),
                ),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  '$_osNameBadge  $osName 虚拟机',
                  style: const TextStyle(fontSize: 12, color: Colors.white54),
                ),
                Text(_phaseText,
                    style: const TextStyle(fontSize: 14, fontWeight: FontWeight.w600),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis),
              ],
            ),
          ),
          // 保活剩余时间
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
            decoration: BoxDecoration(
              color: Colors.white.withOpacity(0.05),
              borderRadius: BorderRadius.circular(20),
            ),
            child: Row(
              children: [
                const Icon(Icons.timer_outlined, size: 15, color: Color(0xFFF59E0B)),
                const SizedBox(width: 6),
                Text(
                  _ready
                      ? '保活剩余 ${_fmt(remaining)}'
                      : '预计保活 $total 分钟',
                  style: const TextStyle(fontSize: 12.5),
                ),
              ],
            ),
          ),
          if (_conn != null) ...[
            const SizedBox(width: 10),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
              decoration: BoxDecoration(
                color: const Color(0xFF22C55E).withOpacity(0.1),
                borderRadius: BorderRadius.circular(20),
              ),
              child: Row(
                children: [
                  const Icon(Icons.lan_outlined, size: 15, color: Color(0xFF22C55E)),
                  const SizedBox(width: 6),
                  Text('${_conn!['host']}:${_conn!['port']}',
                      style: const TextStyle(fontSize: 12.5, color: Color(0xFF86EFAC))),
                ],
              ),
            ),
          ],
          const SizedBox(width: 10),
          _closing
              ? const SizedBox(
                  width: 18, height: 18,
                  child: CircularProgressIndicator(strokeWidth: 2))
              : IconButton(
                  tooltip: '关闭虚拟机',
                  onPressed: _stopVM,
                  icon: const Icon(Icons.power_settings_new, color: Color(0xFFEF4444)),
                ),
        ],
      ),
    );
  }

  String get _osNameBadge => '●';

  String _fmt(int min) {
    final h = min ~/ 60, m = min % 60;
    return h > 0 ? '$h 时 $m 分' : '$m 分钟';
  }

  // ---------- 屏幕 ----------
  Widget _screenArea() {
    if (_ready && _conn != null) {
      final host = _conn!['host'] as String;
      final port = (_conn!['port'] ?? 5900) as int;
      final password = (_conn!['password'] ?? '') as String;
      return Container(
        color: Colors.black,
        padding: _fullscreen ? EdgeInsets.zero : const EdgeInsets.all(10),
        child: ClipRRect(
          borderRadius:
              _fullscreen ? BorderRadius.zero : BorderRadius.circular(10),
          child: InteractiveViewer(
            constrained: false,
            maxScale: 5,
            child: SizedBox(
              width: MediaQuery.of(context).size.width,
              child: RemoteFrameBufferWidget(
                hostName: host,
                port: port,
                password: password.isEmpty ? null : password,
                connectingWidget: Center(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: const [
                      CircularProgressIndicator(),
                      SizedBox(height: 14),
                      Text('正在连接远程桌面…',
                          style: TextStyle(color: Colors.white60)),
                    ],
                  ),
                ),
                onError: (e) {
                  if (!mounted) return;
                  ScaffoldMessenger.of(context).showSnackBar(SnackBar(
                    content: Text('桌面连接中断：$e（虚拟机可能仍在开机，稍后自动重试）'),
                  ));
                },
              ),
            ),
          ),
        ),
      );
    }
    // 未就绪：黑色屏幕占位
    return Container(
      color: Colors.black,
      margin: _fullscreen ? EdgeInsets.zero : const EdgeInsets.all(10),
      child: Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            _bootAnimation(),
            const SizedBox(height: 24),
            Text(
              _phaseText,
              textAlign: TextAlign.center,
              style: const TextStyle(color: Colors.white70, fontSize: 15),
            ),
            const SizedBox(height: 10),
            Text(
              'GitHub PC 正在为你申请一台 ${_osLabel()} 虚拟机\n并已内置 darling-net 组网，开机后屏幕会出现在这里',
              textAlign: TextAlign.center,
              style: TextStyle(color: Colors.white.withOpacity(0.35), fontSize: 12.5, height: 1.8),
            ),
          ],
        ),
      ),
    );
  }

  String _osLabel() =>
      {'linux': 'Linux', 'windows': 'Windows', 'macos': 'macOS'}[widget.os] ?? widget.os;

  Widget _bootAnimation() {
    // 简单的“屏幕呼吸”动画
    return TweenAnimationBuilder<double>(
      tween: Tween(begin: 0.4, end: 1),
      duration: const Duration(seconds: 2),
      curve: Curves.easeInOut,
      builder: (ctx, v, _) => Container(
        width: 96,
        height: 60,
        decoration: BoxDecoration(
          borderRadius: BorderRadius.circular(8),
          border: Border.all(color: Color.lerp(const Color(0xFF1F2937), const Color(0xFF3B82F6), v)!,
              width: 2),
        ),
        child: Icon(Icons.desktop_windows_outlined,
            color: Color.lerp(Colors.white24, const Color(0xFF60A5FA), v)),
      ),
      onEnd: () => setState(() {}),
    );
  }

  // ---------- 底部工具条 ----------
  Widget _footer() {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
      decoration: BoxDecoration(
        color: const Color(0xFF111827),
        border: Border(top: BorderSide(color: Colors.white.withOpacity(0.06))),
      ),
      child: Row(
        children: [
          Text(
            '屏幕内可直接键鼠操作 · 双指缩放画面',
            style: TextStyle(fontSize: 12, color: Colors.white.withOpacity(0.35)),
          ),
          const Spacer(),
          FilledButton.tonalIcon(
            onPressed: _toggleFullscreen,
            style: FilledButton.styleFrom(
              minimumSize: const Size(0, 38),
              backgroundColor: Colors.white.withOpacity(0.08),
            ),
            icon: const Icon(Icons.fullscreen, size: 20),
            label: const Text('全屏'),
          ),
        ],
      ),
    );
  }

  @override
  void onWindowEnterFullScreen() {
    if (!_fullscreen) setState(() => _fullscreen = true);
  }

  @override
  void onWindowLeaveFullScreen() {
    if (_fullscreen) setState(() => _fullscreen = false);
  }
}
