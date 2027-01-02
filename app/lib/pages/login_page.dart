import 'dart:io';

import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';

import '../services/backend.dart';

class LoginPage extends StatefulWidget {
  final ValueChanged<String> onLoggedIn;
  const LoginPage({super.key, required this.onLoggedIn});

  @override
  State<LoginPage> createState() => _LoginPageState();
}

class _LoginPageState extends State<LoginPage> {
  static const accent = Color(0xFF0969DA);
  static const border = Color(0xFFD0D7DE);
  static const ink = Color(0xFF1F2328);
  static const muted = Color(0xFF656D76);

  final _keyCtrl = TextEditingController();
  bool _busy = false;
  List<String> _errors = [];

  @override
  void initState() {
    super.initState();
    final f = File('${Platform.environment['HOME'] ?? '.'}/.github-pc/credentials.key');
    if (f.existsSync()) _keyCtrl.text = f.readAsStringSync().trim();
  }

  Future<void> _login() async {
    final key = _keyCtrl.text.trim();
    if (key.isEmpty) {
      setState(() => _errors = ['请先填写 GitHub Key']);
      return;
    }
    setState(() {
      _busy = true;
      _errors = [];
    });
    try {
      final ok = await Backend.instance.ensureRunning();
      if (!ok) {
        throw BackendError('本地后端服务启动失败，请检查 bin/github-pc-backend 是否存在', []);
      }
      final user = await Backend.instance.login(key);
      final f = File('${Platform.environment['HOME'] ?? '.'}/.github-pc/credentials.key');
      f.parent.createSync(recursive: true);
      f.writeAsStringSync(key);
      widget.onLoggedIn(user);
    } catch (e) {
      final errs = e is BackendError && e.errors.isNotEmpty ? e.errors : [e.toString()];
      if (mounted) setState(() => _errors = errs);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _openGetKey() async {
    final url = Uri.parse(
        'https://github.com/settings/tokens/new?scopes=repo,workflow&description=GitHub%20PC');
    if (!await launchUrl(url, mode: LaunchMode.externalApplication)) {
      setState(() => _errors = ['无法打开浏览器，请手动访问 github.com/settings/tokens/new']);
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      backgroundColor: const Color(0xFFF6F8FA),
      body: Center(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 420),
          child: Container(
            padding: const EdgeInsets.all(28),
            decoration: BoxDecoration(
              color: Colors.white,
              border: Border.all(color: border),
              borderRadius: BorderRadius.circular(8),
            ),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Row(
                  children: [
                    Container(
                      width: 32,
                      height: 32,
                      decoration: BoxDecoration(
                        color: const Color(0xFFEFF1F3),
                        borderRadius: BorderRadius.circular(6),
                      ),
                      child: const Icon(Icons.desktop_windows_outlined, size: 19, color: ink),
                    ),
                    const SizedBox(width: 10),
                    const Text('GitHub PC',
                        style: TextStyle(
                            fontSize: 17, fontWeight: FontWeight.w600, color: ink)),
                  ],
                ),
                const SizedBox(height: 6),
                const Text('填入 GitHub Personal Access Token，一键创建云虚拟机',
                    style: TextStyle(fontSize: 12.5, color: muted)),
                const SizedBox(height: 24),
                Row(
                  children: [
                    const Text('GitHub Key',
                        style: TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: ink)),
                    const Spacer(),
                    InkWell(
                      onTap: _openGetKey,
                      child: const Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(Icons.open_in_new, size: 13, color: accent),
                          SizedBox(width: 3),
                          Text('获取 KEY',
                              style: TextStyle(
                                  color: accent, fontSize: 12.5, fontWeight: FontWeight.w600)),
                        ],
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 7),
                TextField(
                  controller: _keyCtrl,
                  obscureText: true,
                  autofocus: true,
                  onSubmitted: (_) => _login(),
                  decoration: const InputDecoration(hintText: 'ghp_…'),
                ),
                const SizedBox(height: 8),
                const Text('需包含 repo 与 workflow 权限；Key 仅保存在本机。',
                    style: TextStyle(fontSize: 11.5, color: muted)),
                if (_errors.isNotEmpty) ...[
                  const SizedBox(height: 14),
                  Container(
                    padding: const EdgeInsets.all(10),
                    decoration: BoxDecoration(
                      color: const Color(0xFFFFEBEB),
                      border: Border.all(color: const Color(0xFFFFCECB)),
                      borderRadius: BorderRadius.circular(6),
                    ),
                    child: SelectableText(
                      _errors.join('\n'),
                      style: const TextStyle(
                          fontSize: 12, color: Color(0xFFCF222E), height: 1.55),
                    ),
                  ),
                ],
                const SizedBox(height: 18),
                _busy
                    ? const Center(child: CircularProgressIndicator(strokeWidth: 2))
                    : FilledButton.icon(
                        onPressed: _login,
                        icon: const Icon(Icons.login, size: 16),
                        label: const Text('登录'),
                      ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
