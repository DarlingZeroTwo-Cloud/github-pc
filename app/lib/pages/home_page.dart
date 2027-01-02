import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_rfb/flutter_rfb.dart';
import 'package:window_manager/window_manager.dart';

import '../services/backend.dart';

/// 主界面：顶栏左上仓库下拉选择 / 右上用户；左侧按系统分组的已开机机器，
/// 点击进入桌面；右侧黑色大屏 + 进度 + 错误 + 全屏。
class HomePage extends StatefulWidget {
  final String user;
  final VoidCallback onLogout;
  const HomePage({super.key, required this.user, required this.onLogout});

  @override
  State<HomePage> createState() => _HomePageState();
}

class _HomePageState extends State<HomePage> with WindowListener {
  static const accent = Color(0xFF0969DA);
  static const sidebar = Color(0xFFF6F8FA);
  static const border = Color(0xFFD0D7DE);
  static const ink = Color(0xFF1F2328);
  static const muted = Color(0xFF656D76);
  static const green = Color(0xFF1A7F37);

  List<Map<String, dynamic>> _repos = [];
  bool _loadingRepos = true;
  String? _selectedRepo;
  String _os = 'linux';
  int _keepalive = 330;

  /// 所有已开机 / 开机中的机器（来自 /api/vm/list）
  List<Map<String, dynamic>> _machines = [];

  /// 当前选中仓库的 VM 状态
  Map<String, dynamic>? _vm;
  bool _starting = false;
  bool _fullscreen = false;
  bool _crossDeskLaunching = false;
  bool _controlHintVisible = false;
  Timer? _statusTimer;
  Timer? _controlHintTimer;

  bool _diagnosing = false;
  List<Map<String, dynamic>>? _checks;
  String? _diagError;

  @override
  void initState() {
    super.initState();
    windowManager.addListener(this);
    _refreshRepos();
    // 持续刷新设备列表与当前机器状态，切换仓库后也能自动恢复桌面
    _statusTimer = Timer.periodic(const Duration(seconds: 4), (_) {
      _refreshMachines();
      if (_selectedRepo != null) _refreshStatus();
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
      await _refreshMachines();
      await _refreshStatus();
    } catch (e) {
      if (!mounted) return;
      setState(() => _loadingRepos = false);
      _banner('读取仓库失败：$e');
    }
  }

  Future<void> _refreshMachines() async {
    try {
      final d = await Backend.instance.vmList();
      if (!mounted) return;
      setState(() => _machines = (d['machines'] as List? ?? []).cast<Map<String, dynamic>>());
    } catch (_) {}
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

  /// 从左侧设备列表点击进入某台机器的桌面
  Future<void> _openMachine(Map<String, dynamic> m) async {
    final repo = m['repo'] as String;
    setState(() {
      _selectedRepo = repo;
      _checks = null;
      _starting = false;
      _vm = m['phase'] == 'ready'
          ? {
              'phase': 'ready',
              'phase_text': '虚拟机已就绪，可以连接桌面',
              'conn': m['conn'],
              'keepalive_remaining_min': m['keepalive_remaining_min'] ?? 0,
              'os': m['os'],
              'errors': <String>[],
              'timeline': <String>[],
            }
          : null;
    });
    await _refreshStatus();
  }

  Future<void> _selectRepo(String repo) async {
    if (repo == _selectedRepo) return;
    setState(() {
      _selectedRepo = repo;
      _checks = null;
      _starting = false;
      _vm = null;
    });
    await _refreshStatus();
  }

  Future<void> _startVM({String? osOverride}) async {
    final repo = _selectedRepo;
    if (repo == null) {
      _banner('请先在左上角选择或创建一个仓库');
      return;
    }
    final os = osOverride ?? _os;
    setState(() {
      _os = os;
      _starting = true;
      _checks = null;
      _vm = {
        'phase': 'applying',
        'os': os,
        'phase_text': '正在提交开机申请…',
        'errors': <String>[],
        'timeline': <String>[],
      };
    });
    try {
      await Backend.instance.startVM(repo, os, _keepalive);
      await _refreshStatus();
      await _refreshMachines();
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

  Future<void> _stopVM({String? repoOverride}) async {
    final repo = repoOverride ?? _selectedRepo;
    if (repo == null) return;
    try {
      await Backend.instance.stopVM(repo);
      await _refreshStatus();
      await _refreshMachines();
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
          if (_fullscreen && _controlHintVisible)
            Positioned(
              top: 14,
              left: 0,
              right: 0,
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
        ],
      ),
    );
  }

  // ---------- 顶部标题栏：左上仓库下拉，右上用户 ----------
  Widget _titleBar() => Container(
        height: 50,
        padding: const EdgeInsets.symmetric(horizontal: 14),
        decoration: const BoxDecoration(
            color: Colors.white, border: Border(bottom: BorderSide(color: border))),
        child: Row(
          children: [
            const Icon(Icons.desktop_windows_outlined, size: 19, color: accent),
            const SizedBox(width: 8),
            const Text('GitHub PC',
                style: TextStyle(fontWeight: FontWeight.w600, fontSize: 14, color: ink)),
            const SizedBox(width: 18),
            Container(width: 1, height: 20, color: border),
            const SizedBox(width: 14),
            // 左上仓库下拉选择器
            PopupMenuButton<String>(
              tooltip: '选择仓库',
              offset: const Offset(0, 36),
              onSelected: _handleRepoSelected,
              itemBuilder: (ctx) => [
                const PopupMenuItem<String>(
                  enabled: false,
                  child: Text('切换仓库',
                      style: TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: muted)),
                ),
                ..._repos.map((r) {
                  final name = r['full_name'] as String;
                  return PopupMenuItem<String>(
                    value: name,
                    child: Row(
                      children: [
                        Icon(Icons.folder_outlined,
                            size: 15, color: name == _selectedRepo ? accent : muted),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(name,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(
                                  fontSize: 13,
                                  fontWeight: name == _selectedRepo ? FontWeight.w600 : FontWeight.normal,
                                  color: ink)),
                        ),
                        if (name == _selectedRepo)
                          const Icon(Icons.check, size: 15, color: accent),
                      ],
                    ),
                  );
                }),
                const PopupMenuDivider(),
                const PopupMenuItem<String>(
                  value: '__create__',
                  child: Row(
                    children: [
                      Icon(Icons.add_circle_outline, size: 15, color: accent),
                      SizedBox(width: 8),
                      Text('新建仓库…', style: TextStyle(fontSize: 13, color: accent)),
                    ],
                  ),
                ),
              ],
              child: Container(
                padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 7),
                decoration: BoxDecoration(
                  color: sidebar,
                  borderRadius: BorderRadius.circular(6),
                  border: Border.all(color: border),
                ),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(Icons.folder_outlined, size: 15, color: muted),
                    const SizedBox(width: 7),
                    ConstrainedBox(
                      constraints: const BoxConstraints(maxWidth: 220),
                      child: Text(_selectedRepo ?? '选择仓库',
                          overflow: TextOverflow.ellipsis,
                          style: const TextStyle(fontSize: 13, fontWeight: FontWeight.w600, color: ink)),
                    ),
                    const SizedBox(width: 6),
                    const Icon(Icons.keyboard_arrow_down, size: 16, color: muted),
                  ],
                ),
              ),
            ),
            IconButton(
              tooltip: '刷新仓库',
              icon: const Icon(Icons.refresh, size: 16, color: muted),
              onPressed: _refreshRepos,
              visualDensity: VisualDensity.compact,
            ),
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
            const Icon(Icons.account_circle_outlined, size: 18, color: muted),
            const SizedBox(width: 6),
            Text(widget.user, style: const TextStyle(fontSize: 12.5, color: ink)),
            IconButton(
              tooltip: '退出登录',
              icon: const Icon(Icons.logout_outlined, size: 17, color: muted),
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

  // 处理下拉里的「新建仓库」
  void _handleRepoSelected(String value) {
    if (value == '__create__') {
      _createRepo();
    } else {
      _selectRepo(value);
    }
  }

  // ---------- 左侧边栏：按系统分组的已开机机器 ----------
  Widget _sidebar() => SizedBox(
        width: 248,
        child: Container(
          color: sidebar,
          decoration: const BoxDecoration(border: Border(right: BorderSide(color: border))),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(14, 14, 10, 8),
                child: Row(
                  children: [
                    const Text('我的机器',
                        style: TextStyle(fontSize: 13, fontWeight: FontWeight.w600, color: ink)),
                    const Spacer(),
                    IconButton(
                      tooltip: '刷新',
                      icon: const Icon(Icons.refresh, size: 15),
                      onPressed: () {
                        _refreshMachines();
                        _refreshStatus();
                      },
                      visualDensity: VisualDensity.compact,
                      color: muted,
                    ),
                  ],
                ),
              ),
              Expanded(
                child: ListView(
                  padding: const EdgeInsets.symmetric(horizontal: 10),
                  children: [
                    _machineGroup('Windows', 'windows'),
                    _machineGroup('Linux', 'linux'),
                    _machineGroup('macOS', 'macos'),
                  ],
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

  Widget _machineGroup(String label, String os) {
    final items = _machines.where((m) => (m['os'] ?? '') == os).toList();
    return Padding(
      padding: const EdgeInsets.only(bottom: 14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 6),
            child: Row(
              children: [
                Icon(_osIcon(os), size: 14, color: muted),
                const SizedBox(width: 6),
                Text(label, style: const TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: muted)),
                const SizedBox(width: 6),
                if (items.isNotEmpty)
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
                    decoration: BoxDecoration(
                      color: const Color(0xFFE6EEF6), borderRadius: BorderRadius.circular(9)),
                    child: Text('${items.length}',
                        style: const TextStyle(fontSize: 10.5, fontWeight: FontWeight.w600, color: accent)),
                  ),
              ],
            ),
          ),
          if (items.isEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 4),
              child: Text('暂无已开机机器',
                  style: TextStyle(fontSize: 11.5, color: muted.withOpacity(0.7))),
            )
          else
            ...items.map((m) => _machineTile(m)),
        ],
      ),
    );
  }

  IconData _osIcon(String os) {
    switch (os) {
      case 'windows':
        return Icons.window;
      case 'macos':
        return Icons.laptop_mac_outlined;
      default:
        return Icons.computer_rounded;
    }
  }

  Widget _machineTile(Map<String, dynamic> m) {
    final repo = m['repo'] as String;
    final phase = m['phase'] as String? ?? '';
    final ready = phase == 'ready';
    final remain = (m['keepalive_remaining_min'] ?? 0) as int;
    final selected = repo == _selectedRepo;
    return Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: InkWell(
        borderRadius: BorderRadius.circular(7),
        onTap: () => _openMachine(m),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 9),
          decoration: BoxDecoration(
            color: selected ? const Color(0xFFDDF4FF) : Colors.white,
            borderRadius: BorderRadius.circular(7),
            border: Border.all(color: selected ? const Color(0xFFB6E3FF) : border),
          ),
          child: Row(
            children: [
              Container(
                width: 8, height: 8,
                decoration: BoxDecoration(
                  color: ready ? green : const Color(0xFFD29922),
                  shape: BoxShape.circle),
              ),
              const SizedBox(width: 9),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(repo.split('/').last,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                            fontSize: 13,
                            fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
                            color: ink)),
                    const SizedBox(height: 2),
                    Text(ready ? '已开机 · 剩余 ${remain ~/ 60}时${remain % 60}分' : '开机中…',
                        style: TextStyle(fontSize: 11, color: ready ? muted : const Color(0xFF9A6700))),
                  ],
                ),
              ),
              if (ready) ...[
                IconButton(
                  tooltip: '关机',
                  icon: const Icon(Icons.power_settings_new, size: 15, color: muted),
                  visualDensity: VisualDensity.compact,
                  onPressed: () => _stopVM(repoOverride: repo),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }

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
          const SizedBox(width: 10),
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
          FilledButton.icon(
            onPressed: _starting ? null : () => _startVM(),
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

  Future<void> _openCrossDesk(Map<String, dynamic> conn) async {
    setState(() => _crossDeskLaunching = true);
    try {
      await Backend.instance.launchCrossDesk(
        (conn['crossdesk_id'] ?? '') as String,
        (conn['crossdesk_password'] ?? '') as String,
      );
      _banner('已拉起 CrossDesk 高清桌面，正在自动连接…');
    } catch (e) {
      _banner('拉起 CrossDesk 失败：$e');
    } finally {
      if (mounted) setState(() => _crossDeskLaunching = false);
    }
  }

  Future<void> _openRDP(Map<String, dynamic> conn) async {
    setState(() => _crossDeskLaunching = true);
    try {
      await Backend.instance.launchRDP(
        (conn['host'] ?? '') as String,
        (conn['port'] ?? 3389) as int,
        (conn['username'] ?? 'runneradmin') as String,
        (conn['password'] ?? '') as String,
      );
      _banner('已拉起 Windows RDP 桌面（Tailscale + 3389）…');
    } catch (e) {
      _banner('拉起 RDP 失败：$e');
    } finally {
      if (mounted) setState(() => _crossDeskLaunching = false);
    }
  }

  Widget _screen(String phase) {
    final conn = _vm?['conn'] as Map<String, dynamic>?;
    if (phase == 'ready' && conn != null) {
      final crossDeskId = (conn['crossdesk_id'] ?? '') as String;
      final isCrossDesk = (conn['protocol'] == 'crossdesk') && crossDeskId.isNotEmpty;
      final isRDP = conn['protocol'] == 'rdp';
      return Container(
        color: Colors.black,
        padding: _fullscreen ? EdgeInsets.zero : const EdgeInsets.all(10),
        child: isRDP
            ? Center(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    const Icon(Icons.desktop_windows_outlined, color: Colors.white70, size: 48),
                    const SizedBox(height: 16),
                    const Text('Windows RDP 桌面已就绪',
                        style: TextStyle(color: Colors.white, fontSize: 16, fontWeight: FontWeight.w500)),
                    const SizedBox(height: 6),
                    Text('Tailscale ${conn['host']} · 3389 · 原生 RDP',
                        style: TextStyle(color: Colors.white54, fontSize: 12)),
                    const SizedBox(height: 24),
                    ElevatedButton.icon(
                      onPressed: _crossDeskLaunching ? null : () => _openRDP(conn),
                      icon: _crossDeskLaunching
                          ? const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2))
                          : const Icon(Icons.open_in_new, size: 16),
                      label: Text(_crossDeskLaunching ? '正在拉起 RDP…' : '进入桌面'),
                      style: ElevatedButton.styleFrom(
                        backgroundColor: const Color(0xFF238636),
                        foregroundColor: Colors.white,
                        padding: const EdgeInsets.symmetric(horizontal: 28, vertical: 12),
                      ),
                    ),
                    const SizedBox(height: 12),
                    const Text('全屏键鼠由 Windows RDP 窗口接管，流畅度最佳',
                        style: TextStyle(color: Colors.white38, fontSize: 11)),
                  ],
                ),
              )
            : isCrossDesk
            ? Center(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    const Icon(Icons.desktop_windows_outlined, color: Colors.white70, size: 48),
                    const SizedBox(height: 16),
                    const Text('CrossDesk 高清桌面已就绪',
                        style: TextStyle(color: Colors.white, fontSize: 16, fontWeight: FontWeight.w500)),
                    const SizedBox(height: 6),
                    Text('设备 ID $crossDeskId · P2P 直连 · 硬件编码',
                        style: TextStyle(color: Colors.white54, fontSize: 12)),
                    const SizedBox(height: 24),
                    ElevatedButton.icon(
                      onPressed: _crossDeskLaunching ? null : () => _openCrossDesk(conn),
                      icon: _crossDeskLaunching
                          ? const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2))
                          : const Icon(Icons.open_in_new, size: 16),
                      label: Text(_crossDeskLaunching ? '正在拉起 CrossDesk…' : '进入桌面'),
                      style: ElevatedButton.styleFrom(
                        backgroundColor: const Color(0xFF238636),
                        foregroundColor: Colors.white,
                        padding: const EdgeInsets.symmetric(horizontal: 28, vertical: 12),
                      ),
                    ),
                    const SizedBox(height: 12),
                    const Text('首次使用会自动下载 CrossDesk 便携版；全屏键鼠由 CrossDesk 窗口接管',
                        style: TextStyle(color: Colors.white38, fontSize: 11)),
                  ],
                ),
              )
            : LayoutBuilder(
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
    final text = (_vm?['phase_text'] ?? '在左侧选择已开机机器，或选择系统与仓库点击「开机」') as String;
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
                                size: 17, color: ok ? green : const Color(0xFFCF222E)),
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
}
