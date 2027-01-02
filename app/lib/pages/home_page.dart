import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_rfb/flutter_rfb.dart';
import 'package:window_manager/window_manager.dart';

import '../services/backend.dart';

/// 主界面：左侧仓库/创建/诊断，右侧黑色大屏幕 + 进度 + 错误汇总 + 全屏。
class HomePage extends StatefulWidget {
  final String user;
  final VoidCallback onLogout;
  const HomePage({super.key, required this.user, required this.onLogout});

  @override
  State<HomePage> createState() => _HomePageState();
}

class _HomePageState extends State<HomePage> with WindowListener {
  // 主题：克制的桌面应用风格（中性灰 + GitHub 蓝，无渐变）
  static const accent = Color(0xFF0969DA);
  static const sidebar = Color(0xFFF6F8FA);
  static const border = Color(0xFFD0D7DE);
  static const ink = Color(0xFF1F2328);
  static const muted = Color(0xFF656D76);

  List<Map<String, dynamic>> _repos = [];
  bool _loadingRepos = true;
  String? _selectedRepo;
  String _os = 'linux';
  int _keepalive = 330;

  // 当前 VM 状态
  Map<String, dynamic>? _vm;
  bool _starting = false;
  bool _fullscreen = false;
  bool _controlHintVisible = false;
  Timer? _statusTimer;
  Timer? _controlHintTimer;

  // 诊断
  bool _diagnosing = false;
  List<Map<String, dynamic>>? _checks;
  String? _diagError;

  @override
  void initState() {
    super.initState();
    windowManager.addListener(this);
    _refreshRepos();
    _statusTimer = Timer.periodic(const Duration(seconds: 4), (_) {
      if (_selectedRepo != null && (_vm != null || _starting)) _refreshStatus();
    });
  }

  @override
  void dispose() {
    windowManager.removeListener(this);
    _statusTimer?.cancel();
    _controlHintTimer?.cancel();
    super.dispose();
  }

  Future<void> _refreshRepos() async {
    setState(() => _loadingRepos = true);
    try {
      final list = await Backend.instance.listRepos();
      if (!mounted) return;
      setState(() {
        _repos = list;
        _loadingRepos = false;
        if (_selectedRepo == null && list.isNotEmpty) {
          _selectedRepo = list.first['full_name'] as String;
        }
      });
      _refreshStatus();
    } catch (e) {
      if (!mounted) return;
      setState(() => _loadingRepos = false);
      _banner('读取仓库失败：$e');
    }
  }

  Future<void> _refreshStatus() async {
    if (_selectedRepo == null) return;
    try {
      final s = await Backend.instance.vmStatus(_selectedRepo!);
      if (!mounted) return;
      setState(() {
        _vm = s;
        if ((s['phase'] ?? 'idle') != 'applying' &&
            (s['phase'] ?? 'idle') != 'booting') {
          _starting = false;
        }
      });
    } catch (_) {}
  }

  Future<void> _startVM() async {
    final repo = _selectedRepo;
    if (repo == null) {
      _banner('请先在左侧选择或创建一个仓库');
      return;
    }
    // 立即切到「正在申请」状态，窗口马上给出反馈
    setState(() {
      _starting = true;
      _vm = {
        'phase': 'applying',
        'phase_text': '正在提交开机申请…',
        'errors': <String>[],
        'timeline': <String>[],
      };
    });
    try {
      await Backend.instance.startVM(repo, _os, _keepalive);
      await _refreshStatus();
    } catch (e) {
      final errs = e is BackendError ? e.errors : [e.toString()];
      if (!mounted) return;
      setState(() {
        _starting = false;
        _vm = {
          ...?_vm,
          'phase': 'error',
          'phase_text': '开机申请失败',
          'errors': errs,
        };
      });
    }
  }

  Future<void> _stopVM() async {
    if (_selectedRepo == null) return;
    try {
      await Backend.instance.stopVM(_selectedRepo!);
      await _refreshStatus();
    } catch (e) {
      _banner('关闭失败：$e');
    }
  }

  Future<void> _createRepo() async {
    final ctrl = TextEditingController();
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('新建公开仓库', style: TextStyle(fontSize: 16, color: ink)),
        content: SizedBox(
          width: 360,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Text('仓库将创建为公开，GitHub Actions 免费额度不限。',
                  style: TextStyle(fontSize: 12.5, color: muted)),
              const SizedBox(height: 14),
              TextField(
                controller: ctrl,
                autofocus: true,
                decoration: const InputDecoration(
                  labelText: '仓库名称',
                  hintText: '例如 my-cloud-pc',
                  border: OutlineInputBorder(),
                ),
                onSubmitted: (_) => Navigator.pop(ctx, true),
              ),
            ],
          ),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('取消')),
          FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('创建')),
        ],
      ),
    );
    if (ok != true) return;
    final name = ctrl.text.trim();
    if (name.isEmpty) return;
    try {
      final full = await Backend.instance.createRepo(name);
      await _refreshRepos();
      if (mounted) setState(() => _selectedRepo = full);
    } catch (e) {
      final errs = e is BackendError ? e.errors : [e.toString()];
      _showErrors('创建仓库失败', errs);
    }
  }

  Future<void> _runDiagnose() async {
    setState(() => _diagnosing = true);
    try {
      final d = await Backend.instance.diagnose();
      if (!mounted) return;
      setState(() {
        _checks = (d['checks'] as List).cast<Map<String, dynamic>>();
        _diagError = null;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _diagError = e.toString());
    } finally {
      if (mounted) setState(() => _diagnosing = false);
    }
  }

  void _showErrors(String title, List<String> errors) {
    showDialog(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(title, style: const TextStyle(fontSize: 16, color: ink)),
        content: SizedBox(
          width: 520,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Text('以下为一次性收集到的全部错误：',
                  style: TextStyle(fontSize: 12.5, color: muted)),
              const SizedBox(height: 10),
              ConstrainedBox(
                constraints: const BoxConstraints(maxHeight: 320),
                child: SingleChildScrollView(
                  child: SelectableText(errors.join('\n'),
                      style: const TextStyle(fontSize: 12.5, color: Color(0xFFCF222E), height: 1.6)),
                ),
              ),
            ],
          ),
        ),
        actions: [
          TextButton(
            onPressed: () {
              Clipboard.setData(ClipboardData(text: errors.join('\n')));
              Navigator.pop(ctx);
              _banner('已复制全部错误');
            },
            child: const Text('复制全部错误'),
          ),
          FilledButton(onPressed: () => Navigator.pop(ctx), child: const Text('知道了')),
        ],
      ),
    );
  }

  void _banner(String msg) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(msg)));
  }

  Future<void> _toggleFullscreen() async {
    final next = !_fullscreen;
    await windowManager.setFullScreen(next);
    setState(() {
      _fullscreen = next;
      if (next) {
        _controlHintVisible = true;
        _controlHintTimer?.cancel();
        _controlHintTimer = Timer(const Duration(seconds: 4), () {
          if (mounted) setState(() => _controlHintVisible = false);
        });
      } else {
        _controlHintVisible = false;
      }
    });
  }

  /// Ctrl+G / 退出按钮：离开全屏操控，恢复本机鼠标键盘。
  Future<void> _exitControl() async {
    if (!_fullscreen) return;
    await windowManager.setFullScreen(false);
    setState(() {
      _fullscreen = false;
      _controlHintVisible = false;
    });
  }

  void _showControlHint() {
    if (!_fullscreen) return;
    setState(() => _controlHintVisible = true);
    _controlHintTimer?.cancel();
    _controlHintTimer = Timer(const Duration(seconds: 4), () {
      if (mounted) setState(() => _controlHintVisible = false);
    });
  }

  @override
  Widget build(BuildContext context) {
    return Material(
      color: Colors.white,
      child: Stack(
        children: [
          Column(
            children: [
              if (!_fullscreen) _titleBar(),
              Expanded(
                child: Row(
                  children: [
                    if (!_fullscreen) _sidebar(),
                    Expanded(child: _mainArea()),
                  ],
                ),
              ),
            ],
          ),
          // 全屏操控时的轻量提示条：不抢焦点，几秒后自动淡出。
          if (_fullscreen && _controlHintVisible)
            Positioned(
              top: 14,
              left: 0,
              right: 0,
              child: IgnorePointer(
                ignoring: false,
                child: Center(
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
                    decoration: BoxDecoration(
                      color: const Color(0xCC1F2328),
                      borderRadius: BorderRadius.circular(8),
                    ),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        const Icon(Icons.mouse_outlined, size: 15, color: Colors.white70),
                        const SizedBox(width: 8),
                        const Text('键鼠已直连虚拟机 · Ctrl+G 退出操控',
                            style: TextStyle(fontSize: 12.5, color: Colors.white)),
                        const SizedBox(width: 10),
                        TextButton(
                          onPressed: _exitControl,
                          style: TextButton.styleFrom(
                            foregroundColor: const Color(0xFF79C0FF),
                            minimumSize: const Size(0, 24),
                            padding: const EdgeInsets.symmetric(horizontal: 8),
                          ),
                          child: const Text('退出', style: TextStyle(fontSize: 12)),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }

  // ---------- 顶部标题栏 ----------
  Widget _titleBar() => Container(
        height: 48,
        padding: const EdgeInsets.symmetric(horizontal: 14),
        decoration: const BoxDecoration(
            color: Colors.white, border: Border(bottom: BorderSide(color: border))),
        child: Row(
          children: [
            const Icon(Icons.desktop_windows_outlined, size: 18, color: accent),
            const SizedBox(width: 8),
            const Text('GitHub PC',
                style: TextStyle(fontWeight: FontWeight.w600, fontSize: 14, color: ink)),
            const Spacer(),
            TextButton.icon(
              onPressed: _diagnosing ? null : _runDiagnose,
              icon: _diagnosing
                  ? const SizedBox(
                      width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2))
                  : const Icon(Icons.health_and_safety_outlined, size: 16),
              label: const Text('一键诊断'),
              style: TextButton.styleFrom(foregroundColor: muted),
            ),
            const VerticalDivider(width: 20),
            Text(widget.user, style: const TextStyle(fontSize: 12.5, color: muted)),
            IconButton(
              tooltip: '退出登录',
              icon: const Icon(Icons.logout_outlined, size: 17),
              onPressed: () async {
                final f = File('${Platform.environment['HOME'] ?? '.'}/.github-pc/credentials.key');
                if (f.existsSync()) f.deleteSync();
                if (!mounted) return;
                widget.onLogout();
              },
            ),
          ],
        ),
      );

  // ---------- 左侧仓库栏 ----------
  Widget _sidebar() => SizedBox(
        width: 272,
        child: Container(
          color: sidebar,
          decoration: const BoxDecoration(border: Border(right: BorderSide(color: border))),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(12, 12, 12, 8),
                child: Row(
                  children: [
                    const Text('仓库',
                        style: TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: muted)),
                    const Spacer(),
                    IconButton(
                      tooltip: '刷新',
                      icon: const Icon(Icons.refresh, size: 15),
                      onPressed: _refreshRepos,
                      visualDensity: VisualDensity.compact,
                      color: muted,
                    ),
                    IconButton(
                      tooltip: '创建仓库',
                      icon: const Icon(Icons.add, size: 17),
                      onPressed: _createRepo,
                      visualDensity: VisualDensity.compact,
                      color: accent,
                    ),
                  ],
                ),
              ),
              Expanded(
                child: _loadingRepos
                    ? const Center(child: CircularProgressIndicator(strokeWidth: 2))
                    : ListView(
                        padding: const EdgeInsets.symmetric(horizontal: 8),
                        children: _repos.map((r) {
                          final name = r['full_name'] as String;
                          final selected = name == _selectedRepo;
                          return Padding(
                            padding: const EdgeInsets.only(bottom: 2),
                            child: InkWell(
                              borderRadius: BorderRadius.circular(6),
                              onTap: () => setState(() {
                                _selectedRepo = name;
                                _vm = null;
                                _checks = null;
                              }),
                              child: Container(
                                padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 9),
                                decoration: BoxDecoration(
                                  color: selected ? const Color(0xFFDDF4FF) : Colors.transparent,
                                  borderRadius: BorderRadius.circular(6),
                                  border: selected
                                      ? Border.all(color: const Color(0xFFB6E3FF))
                                      : null,
                                ),
                                child: Row(
                                  children: [
                                    Icon(Icons.folder_outlined,
                                        size: 15, color: selected ? accent : muted),
                                    const SizedBox(width: 8),
                                    Expanded(
                                      child: Text(name.split('/').last,
                                          overflow: TextOverflow.ellipsis,
                                          style: TextStyle(
                                              fontSize: 13,
                                              fontWeight: selected ? FontWeight.w600 : FontWeight.normal,
                                              color: ink)),
                                    ),
                                    if (r['private'] == true)
                                      const Icon(Icons.lock_outline, size: 12, color: muted),
                                  ],
                                ),
                              ),
                            ),
                          );
                        }).toList(),
                      ),
              ),
              const Divider(height: 1, color: border),
              Padding(
                padding: const EdgeInsets.all(12),
                child: OutlinedButton.icon(
                  onPressed: _createRepo,
                  icon: const Icon(Icons.create_new_folder_outlined, size: 16),
                  label: const Text('创建仓库'),
                  style: OutlinedButton.styleFrom(
                    foregroundColor: ink, side: const BorderSide(color: border),
                    minimumSize: const Size(0, 36),
                  ),
                ),
              ),
            ],
          ),
        ),
      );

  // ---------- 右侧主区域 ----------
  Widget _mainArea() {
    if (_checks != null) return _diagnosePanel();
    final phase = (_vm?['phase'] ?? 'idle') as String;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _controlBar(phase),
        Expanded(child: _screen(phase)),
        if (!_fullscreen) _bottomBar(phase),
      ],
    );
  }

  Widget _controlBar(String phase) {
    final errors = ((_vm?['errors'] as List?) ?? []).cast<String>();
    final remain = (_vm?['keepalive_remaining_min'] ?? 0) as int;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
      decoration: const BoxDecoration(
          color: Colors.white, border: Border(bottom: BorderSide(color: border))),
      child: Row(
        children: [
          Flexible(
            child: Text(_selectedRepo ?? '未选择仓库',
                overflow: TextOverflow.ellipsis,
                style: const TextStyle(fontSize: 13, fontWeight: FontWeight.w600, color: ink)),
          ),
          const SizedBox(width: 10),
          Container(width: 1, height: 18, color: border),
          const SizedBox(width: 10),
          // 系统选择
          SizedBox(
            height: 30,
            child: SegmentedButton<String>(
              segments: const [
                ButtonSegment(value: 'linux', label: Text('Linux')),
                ButtonSegment(value: 'windows', label: Text('Windows')),
                ButtonSegment(value: 'macos', label: Text('macOS')),
              ],
              selected: {_os},
              onSelectionChanged: (s) => setState(() => _os = s.first),
              style: ButtonStyle(
                visualDensity: VisualDensity.compact,
                textStyle: WidgetStateProperty.all(const TextStyle(fontSize: 12.5)),
              ),
            ),
          ),
          // 保活
          SizedBox(
            height: 30,
            child: SegmentedButton<int>(
              segments: const [
                ButtonSegment(value: 60, label: Text('1h')),
                ButtonSegment(value: 180, label: Text('3h')),
                ButtonSegment(value: 330, label: Text('5.5h')),
              ],
              selected: {_keepalive},
              onSelectionChanged: (s) => setState(() => _keepalive = s.first),
              style: ButtonStyle(
                visualDensity: VisualDensity.compact,
                textStyle: WidgetStateProperty.all(const TextStyle(fontSize: 12.5)),
              ),
            ),
          ),
          const SizedBox(width: 10),
          const Spacer(),
          if (phase == 'ready') ...[
            Text('保活剩余 ${remain ~/ 60}时${remain % 60}分',
                style: const TextStyle(fontSize: 12.5, color: muted)),
            const SizedBox(width: 10),
          ],
          if (errors.isNotEmpty) ...[
            OutlinedButton.icon(
              onPressed: () => _showErrors('开机过程中的全部错误', errors),
              icon: const Icon(Icons.error_outline, size: 15, color: Color(0xFFCF222E)),
              label: Text('${errors.length} 个错误',
                  style: const TextStyle(fontSize: 12.5, color: Color(0xFFCF222E))),
              style: OutlinedButton.styleFrom(
                side: const BorderSide(color: Color(0xFFFFCECB)),
                backgroundColor: const Color(0xFFFFEBEB),
                minimumSize: const Size(0, 32),
              ),
            ),
            const SizedBox(width: 10),
          ],
          if (phase == 'ready') ...[
            OutlinedButton.icon(
              onPressed: _stopVM,
              icon: const Icon(Icons.power_settings_new, size: 15),
              label: const Text('关机'),
              style: OutlinedButton.styleFrom(
                foregroundColor: ink, side: const BorderSide(color: border),
                minimumSize: const Size(0, 32)),
            ),
            const SizedBox(width: 10),
          ],
          // 「开机」按钮在任何状态下都常驻可见，ready 时可与「关机」并存，方便换系统/重新申请
          FilledButton.icon(
            onPressed: _starting ? null : _startVM,
            icon: _starting
                ? const SizedBox(
                    width: 15, height: 15,
                    child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white))
                : const Icon(Icons.play_arrow, size: 17),
            label: Text(_starting ? '申请中…' : '开机'),
            style: FilledButton.styleFrom(
              backgroundColor: accent, minimumSize: const Size(88, 32)),
          ),
        ],
      ),
    );
  }

  Widget _screen(String phase) {
    final conn = _vm?['conn'] as Map<String, dynamic>?;
    if (phase == 'ready' && conn != null) {
      return Container(
        color: Colors.black,
        padding: _fullscreen ? EdgeInsets.zero : const EdgeInsets.all(10),
        // 不再用 InteractiveViewer 包裹：它的拖拽/滚轮手势会吞掉发往虚拟机的
        // 鼠标移动、拖拽与滚轮事件。键鼠事件需直达 RFB 画面。
        child: LayoutBuilder(
          builder: (context, constraints) => Center(
            child: SizedBox(
              width: constraints.maxWidth,
              child: RemoteFrameBufferWidget(
                key: ValueKey('${conn['host']}:${conn['port']}:${conn['started_at'] ?? ''}'),
                hostName: conn['host'] as String,
                port: (conn['port'] ?? 5900) as int,
                password: (conn['password'] ?? '') as String,
                connectingWidget: const Center(
                    child: Text('正在连接远程桌面…', style: TextStyle(color: Colors.white70))),
                onError: (e) => _banner('桌面连接中断：$e'),
                onExitInput: _exitControl,
              ),
            ),
          ),
        ),
      );
    }
    final text = (_vm?['phase_text'] ?? '选择系统与仓库，点击「开机」申请云虚拟机') as String;
    final timeline = ((_vm?['timeline'] as List?) ?? []).cast<String>();
    final errors = ((_vm?['errors'] as List?) ?? []).cast<String>();
    return Container(
      color: const Color(0xFF0D1117),
      margin: _fullscreen ? EdgeInsets.zero : const EdgeInsets.all(10),
      child: Center(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 520),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  if (phase == 'error')
                    const Icon(Icons.error_outline, color: Color(0xFFF85149), size: 22)
                  else if (_starting || phase == 'applying' || phase == 'booting')
                    const SizedBox(
                        width: 18, height: 18,
                        child: CircularProgressIndicator(strokeWidth: 2, color: Color(0xFF58A6FF)))
                  else
                    const Icon(Icons.desktop_windows_outlined, color: Color(0xFF484F58), size: 22),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Text(text,
                        style: const TextStyle(
                            color: Color(0xFFE6EDF3), fontSize: 15, fontWeight: FontWeight.w500)),
                  ),
                ],
              ),
              if (timeline.isNotEmpty) ...[
                const SizedBox(height: 18),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: const Color(0xFF161B22),
                    border: Border.all(color: const Color(0xFF30363D)),
                    borderRadius: BorderRadius.circular(6),
                  ),
                  child: SelectableText(timeline.join('\n'),
                      style: const TextStyle(
                          color: Color(0xFF8B949E), fontSize: 12, fontFamily: 'monospace', height: 1.7)),
                ),
              ],
              if (errors.isNotEmpty) ...[
                const SizedBox(height: 12),
                OutlinedButton.icon(
                  onPressed: () => _showErrors('全部错误详情', errors),
                  icon: const Icon(Icons.bug_report_outlined, size: 15),
                  label: const Text('查看并复制全部错误（便于修 bug）'),
                  style: OutlinedButton.styleFrom(
                    foregroundColor: const Color(0xFFFF7B72),
                    side: const BorderSide(color: Color(0xFF6E3032)),
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }

  Widget _bottomBar(String phase) => Container(
        height: 40,
        padding: const EdgeInsets.symmetric(horizontal: 16),
        decoration: const BoxDecoration(
            color: Colors.white, border: Border(top: BorderSide(color: border))),
        child: Row(
          children: [
            Text('进入画面即接管键鼠 · 全屏后按 Ctrl+G 退出操控',
                style: TextStyle(fontSize: 11.5, color: muted)),
            const Spacer(),
            TextButton.icon(
              onPressed: _toggleFullscreen,
              icon: const Icon(Icons.fullscreen, size: 16),
              label: const Text('全屏操控'),
              style: TextButton.styleFrom(foregroundColor: ink),
            ),
          ],
        ),
      );

  // ---------- 诊断面板 ----------
  Widget _diagnosePanel() {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
          decoration: const BoxDecoration(
              color: Colors.white, border: Border(bottom: BorderSide(color: border))),
          child: Row(
            children: [
              const Text('全链路诊断报告',
                  style: TextStyle(fontSize: 14, fontWeight: FontWeight.w600, color: ink)),
              const Spacer(),
              TextButton.icon(
                onPressed: _runDiagnose,
                icon: const Icon(Icons.refresh, size: 15),
                label: const Text('重新诊断'),
              ),
              TextButton.icon(
                onPressed: () {
                  final lines = (_checks ?? [])
                      .map((c) => '${c['ok'] == true ? '[OK]' : '[ERR]'} ${c['name']}: ${c['detail']}')
                      .join('\n');
                  Clipboard.setData(ClipboardData(text: lines));
                  _banner('已复制完整诊断报告');
                },
                icon: const Icon(Icons.copy_outlined, size: 15),
                label: const Text('复制报告'),
              ),
              IconButton(
                icon: const Icon(Icons.close, size: 17),
                onPressed: () => setState(() => _checks = null),
              ),
            ],
          ),
        ),
        Expanded(
          child: Container(
            color: sidebar,
            padding: const EdgeInsets.all(16),
            child: _diagError != null
                ? Text(_diagError!, style: const TextStyle(color: Color(0xFFCF222E)))
                : ListView.separated(
                    itemCount: _checks?.length ?? 0,
                    separatorBuilder: (_, __) => const SizedBox(height: 6),
                    itemBuilder: (ctx, i) {
                      final c = _checks![i];
                      final ok = c['ok'] == true;
                      return Container(
                        padding: const EdgeInsets.all(12),
                        decoration: BoxDecoration(
                          color: Colors.white,
                          border: Border.all(color: border),
                          borderRadius: BorderRadius.circular(6),
                        ),
                        child: Row(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Icon(ok ? Icons.check_circle_outline : Icons.error_outline,
                                size: 17, color: ok ? const Color(0xFF1A7F37) : const Color(0xFFCF222E)),
                            const SizedBox(width: 10),
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(c['name'] as String,
                                      style: const TextStyle(
                                          fontSize: 13, fontWeight: FontWeight.w600, color: ink)),
                                  const SizedBox(height: 3),
                                  SelectableText(c['detail'] as String,
                                      style: TextStyle(
                                          fontSize: 12, color: ok ? muted : const Color(0xFFCF222E), height: 1.5)),
                                ],
                              ),
                            ),
                          ],
                        ),
                      );
                    },
                  ),
          ),
        ),
      ],
    );
  }

  @override
  void onWindowEnterFullScreen() {
    if (!_fullscreen) setState(() => _fullscreen = true);
    _showControlHint();
  }

  @override
  void onWindowLeaveFullScreen() {
    if (_fullscreen) {
      setState(() {
        _fullscreen = false;
        _controlHintVisible = false;
      });
    }
  }
}
