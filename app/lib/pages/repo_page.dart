import 'package:flutter/material.dart';

import '../services/backend.dart';
import 'desktop_page.dart';

class RepoPage extends StatefulWidget {
  final String user;
  const RepoPage({super.key, required this.user});

  @override
  State<RepoPage> createState() => _RepoPageState();
}

class _RepoPageState extends State<RepoPage> {
  List<Map<String, dynamic>> _repos = [];
  bool _loading = true;
  String? _error;

  @override
  void initState() {
    super.initState();
    _refresh();
  }

  Future<void> _refresh() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final repos = await Backend.instance.listRepos();
      if (!mounted) return;
      setState(() {
        _repos = repos;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _loading = false;
      });
    }
  }

  Future<void> _createRepo() async {
    final ctrl = TextEditingController();
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('创建仓库'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const Text('新建一个仓库用来承载你的云虚拟机：',
                style: TextStyle(fontSize: 13)),
            const SizedBox(height: 14),
            TextField(
              controller: ctrl,
              autofocus: true,
              decoration: const InputDecoration(
                hintText: '例如：my-cloud-pc',
              ),
              onSubmitted: (_) => Navigator.pop(ctx, true),
            ),
            const SizedBox(height: 6),
            Text('将创建为私有仓库',
                style: TextStyle(fontSize: 12, color: Colors.white.withOpacity(0.4))),
          ],
        ),
        actions: [
          TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('取消')),
          FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('创建')),
        ],
      ),
    );
    if (ok != true) return;
    final name = ctrl.text.trim();
    if (name.isEmpty) return;
    try {
      await Backend.instance.createRepo(name);
      _toast('仓库 $name 创建成功');
      _refresh();
    } catch (e) {
      _toast(e.toString());
    }
  }

  void _launch(Map<String, dynamic> repo) {
    showModalBottomSheet(
      context: context,
      backgroundColor: const Color(0xFF151B2C),
      shape: const RoundedRectangleBorder(
          borderRadius: BorderRadius.vertical(top: Radius.circular(20))),
      builder: (ctx) => _LaunchSheet(fullName: repo['full_name'] as String),
    );
  }

  void _toast(String msg) {
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(msg)));
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(
        backgroundColor: Colors.transparent,
        title: Row(
          children: [
            Container(
              width: 30,
              height: 30,
              decoration: BoxDecoration(
                gradient: const LinearGradient(colors: [Color(0xFF3B82F6), Color(0xFF8B5CF6)]),
                borderRadius: BorderRadius.circular(8),
              ),
              child: const Icon(Icons.desktop_windows_outlined, size: 18),
            ),
            const SizedBox(width: 10),
            const Text('GitHub PC', style: TextStyle(fontWeight: FontWeight.bold)),
          ],
        ),
        actions: [
          IconButton(onPressed: _refresh, icon: const Icon(Icons.refresh)),
          IconButton(
              tooltip: '创建仓库',
              onPressed: _createRepo,
              icon: const Icon(Icons.add_box_outlined)),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 14),
            child: Center(
              child: Text(widget.user,
                  style: TextStyle(color: Colors.white.withOpacity(0.7), fontSize: 13)),
            ),
          ),
        ],
      ),
      floatingActionButton: FloatingActionButton.extended(
        onPressed: _createRepo,
        icon: const Icon(Icons.add),
        label: const Text('创建仓库'),
      ),
      body: _loading
          ? const Center(child: CircularProgressIndicator())
          : _error != null
              ? Center(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(_error!, style: const TextStyle(color: Colors.redAccent)),
                      const SizedBox(height: 12),
                      FilledButton(onPressed: _refresh, child: const Text('重试')),
                    ],
                  ),
                )
              : RefreshIndicator(
                  onRefresh: _refresh,
                  child: _repos.isEmpty
                      ? ListView(children: const [
                          SizedBox(height: 160),
                          Center(
                              child: Text('还没有仓库，点右下角「创建仓库」开始吧',
                                  style: TextStyle(color: Colors.white38))),
                        ])
                      : ListView.separated(
                          padding: const EdgeInsets.fromLTRB(20, 12, 20, 90),
                          itemCount: _repos.length,
                          separatorBuilder: (_, __) => const SizedBox(height: 10),
                          itemBuilder: (ctx, i) {
                            final r = _repos[i];
                            return _repoCard(r);
                          },
                        ),
                ),
    );
  }

  Widget _repoCard(Map<String, dynamic> r) {
    return Card(
      margin: EdgeInsets.zero,
      child: InkWell(
        borderRadius: BorderRadius.circular(14),
        onTap: () => _launch(r),
        child: Padding(
          padding: const EdgeInsets.all(16),
          child: Row(
            children: [
              Container(
                width: 44,
                height: 44,
                decoration: BoxDecoration(
                  color: const Color(0xFF3B82F6).withOpacity(0.14),
                  borderRadius: BorderRadius.circular(10),
                ),
                child: const Icon(Icons.cloud_queue_outlined,
                    color: Color(0xFF60A5FA)),
              ),
              const SizedBox(width: 14),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Flexible(
                          child: Text(
                            r['full_name'] ?? '',
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(
                                fontWeight: FontWeight.w600, fontSize: 15),
                          ),
                        ),
                        const SizedBox(width: 8),
                        Container(
                          padding:
                              const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
                          decoration: BoxDecoration(
                            color: (r['private'] == true)
                                ? const Color(0xFF8B5CF6).withOpacity(0.18)
                                : const Color(0xFF22C55E).withOpacity(0.15),
                            borderRadius: BorderRadius.circular(20),
                          ),
                          child: Text(
                            (r['private'] == true) ? '私有' : '公开',
                            style: TextStyle(
                                fontSize: 11,
                                color: (r['private'] == true)
                                    ? const Color(0xFFC4B5FD)
                                    : const Color(0xFF86EFAC)),
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 4),
                    Text(
                      (r['description'] as String?)?.isNotEmpty == true
                          ? r['description']!
                          : '点击开机，选择系统一键启动云虚拟机',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                          fontSize: 12.5, color: Colors.white.withOpacity(0.45)),
                    ),
                  ],
                ),
              ),
              const SizedBox(width: 10),
              FilledButton.tonalIcon(
                onPressed: () => _launch(r),
                icon: const Icon(Icons.power_settings_new, size: 18),
                label: const Text('开机'),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _LaunchSheet extends StatefulWidget {
  final String fullName;
  const _LaunchSheet({required this.fullName});

  @override
  State<_LaunchSheet> createState() => _LaunchSheetState();
}

class _LaunchSheetState extends State<_LaunchSheet> {
  String _os = 'linux';
  int _keepalive = 330;
  bool _busy = false;

  static const _osOptions = {
    'linux': ('Linux', Icons.terminal),
    'windows': ('Windows', Icons.desktop_windows_outlined),
    'macos': ('macOS', Icons.laptop_mac),
  };

  Future<void> _start() async {
    setState(() => _busy = true);
    try {
      await Backend.instance.startVM(widget.fullName, _os, _keepalive);
      if (!mounted) return;
      Navigator.of(context)
        ..pop()
        ..push(MaterialPageRoute(
          builder: (_) => DesktopPage(repo: widget.fullName, os: _os),
        ));
    } catch (e) {
      if (!mounted) return;
      setState(() => _busy = false);
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.toString())));
    }
  }

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.all(22),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text('启动虚拟机 · ${widget.fullName}',
              style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 16)),
          const SizedBox(height: 18),
          Text('选择操作系统', style: TextStyle(fontSize: 13, color: Colors.white.withOpacity(0.6))),
          const SizedBox(height: 10),
          SegmentedButton<String>(
            segments: _osOptions.entries
                .map((e) => ButtonSegment(
                      value: e.key,
                      icon: Icon(e.value.$2, size: 18),
                      label: Text(e.value.$1),
                    ))
                .toList(),
            selected: {_os},
            onSelectionChanged: (s) => setState(() => _os = s.first),
          ),
          const SizedBox(height: 18),
          Text('保活时长（到期后虚拟机自动回收）',
              style: TextStyle(fontSize: 13, color: Colors.white.withOpacity(0.6))),
          const SizedBox(height: 10),
          SegmentedButton<int>(
            segments: const [
              ButtonSegment(value: 60, label: Text('1 小时')),
              ButtonSegment(value: 180, label: Text('3 小时')),
              ButtonSegment(value: 330, label: Text('5.5 小时')),
            ],
            selected: {_keepalive},
            onSelectionChanged: (s) => setState(() => _keepalive = s.first),
          ),
          const SizedBox(height: 22),
          _busy
              ? const Center(child: CircularProgressIndicator())
              : FilledButton.icon(
                  onPressed: _start,
                  icon: const Icon(Icons.play_arrow),
                  label: const Text('开机（申请 GitHub 虚拟机）'),
                ),
          const SizedBox(height: 8),
        ],
      ),
    );
  }
}
