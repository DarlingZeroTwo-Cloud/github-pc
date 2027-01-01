import 'dart:io';

import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';

import '../services/backend.dart';
import 'repo_page.dart';

class LoginPage extends StatefulWidget {
  const LoginPage({super.key});

  @override
  State<LoginPage> createState() => _LoginPageState();
}

class _LoginPageState extends State<LoginPage> {
  final _keyCtrl = TextEditingController();
  bool _busy = false;
  bool _remember = true;

  @override
  void initState() {
    super.initState();
    _loadSavedKey();
  }

  static File _credFile() {
    final home = Platform.environment['HOME'] ?? '.';
    return File('$home/.github-pc/credentials.key');
  }

  Future<void> _loadSavedKey() async {
    try {
      final f = _credFile();
      if (f.existsSync()) {
        final saved = f.readAsStringSync().trim();
        if (saved.isNotEmpty) {
          _keyCtrl.text = saved;
          setState(() => _remember = true);
        }
      }
    } catch (_) {}
  }

  Future<void> _saveKey(String key) async {
    try {
      final f = _credFile();
      f.parent.createSync(recursive: true);
      f.writeAsStringSync(key);
    } catch (_) {}
  }

  Future<void> _login() async {
    final key = _keyCtrl.text.trim();
    if (key.isEmpty) {
      _toast('请先填写你的 GitHub Key');
      return;
    }
    setState(() => _busy = true);
    try {
      await Backend.instance.ensureRunning();
      final user = await Backend.instance.login(key);
      if (_remember) await _saveKey(key);
      if (!mounted) return;
      Navigator.of(context).pushReplacement(MaterialPageRoute(
        builder: (_) => RepoPage(user: user),
      ));
    } catch (e) {
      _toast(e.toString());
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  void _toast(String msg) {
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(msg)));
  }

  Future<void> _openGetKey() async {
    final url = Uri.parse(
        'https://github.com/settings/tokens/new?scopes=repo,workflow&description=GitHub%20PC');
    if (!await launchUrl(url, mode: LaunchMode.externalApplication)) {
      _toast('无法打开浏览器，请手动访问 github.com/settings/tokens');
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: Center(
        child: SingleChildScrollView(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 460),
            child: Padding(
              padding: const EdgeInsets.all(32),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  _logo(),
                  const SizedBox(height: 20),
                  Text(
                    'GitHub PC',
                    textAlign: TextAlign.center,
                    style: Theme.of(context).textTheme.headlineMedium?.copyWith(
                        fontWeight: FontWeight.bold, letterSpacing: 1.2),
                  ),
                  const SizedBox(height: 8),
                  Text(
                    '填入 GitHub Key，一键拥有你的云端电脑\nLinux · Windows · macOS',
                    textAlign: TextAlign.center,
                    style: TextStyle(color: Colors.white.withOpacity(0.55), height: 1.6),
                  ),
                  const SizedBox(height: 36),
                  Row(
                    children: [
                      Text('GitHub Key',
                          style: TextStyle(
                              fontSize: 13, color: Colors.white.withOpacity(0.7))),
                      const Spacer(),
                      InkWell(
                        onTap: _openGetKey,
                        borderRadius: BorderRadius.circular(6),
                        child: const Padding(
                          padding: EdgeInsets.symmetric(horizontal: 6, vertical: 4),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(Icons.open_in_new, size: 14, color: Color(0xFF60A5FA)),
                              SizedBox(width: 4),
                              Text('获取 KEY',
                                  style: TextStyle(
                                      color: Color(0xFF60A5FA),
                                      fontSize: 13,
                                      fontWeight: FontWeight.w600)),
                            ],
                          ),
                        ),
                      ),
                    ],
                  ),
                  const SizedBox(height: 8),
                  TextField(
                    controller: _keyCtrl,
                    obscureText: true,
                    autofocus: true,
                    onSubmitted: (_) => _login(),
                    decoration: const InputDecoration(
                      hintText: 'ghp_… 粘贴你的 Personal Access Token',
                      prefixIcon: Icon(Icons.key_outlined, size: 20),
                    ),
                  ),
                  const SizedBox(height: 12),
                  Row(
                    children: [
                      Checkbox(
                        value: _remember,
                        onChanged: (v) => setState(() => _remember = v ?? true),
                        visualDensity: VisualDensity.compact,
                      ),
                      Text('记住 Key（保存在本机）',
                          style: TextStyle(
                              fontSize: 13, color: Colors.white.withOpacity(0.6))),
                    ],
                  ),
                  const SizedBox(height: 20),
                  _busy
                      ? const Center(child: CircularProgressIndicator())
                      : FilledButton.icon(
                          onPressed: _login,
                          icon: const Icon(Icons.login, size: 20),
                          label: const Text('登录'),
                        ),
                  const SizedBox(height: 16),
                  Text(
                    'Key 仅保存在你的电脑本地，不会上传到任何第三方服务器。\n虚拟机由 GitHub Actions 免费提供，单次最长保活约 5.5 小时。',
                    textAlign: TextAlign.center,
                    style: TextStyle(
                        fontSize: 12,
                        color: Colors.white.withOpacity(0.35),
                        height: 1.7),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  Widget _logo() => Center(
        child: Container(
          width: 84,
          height: 84,
          decoration: BoxDecoration(
            gradient: const LinearGradient(
                begin: Alignment.topLeft,
                end: Alignment.bottomRight,
                colors: [Color(0xFF3B82F6), Color(0xFF8B5CF6)]),
            borderRadius: BorderRadius.circular(22),
          ),
          child: const Icon(Icons.desktop_windows_outlined,
              size: 44, color: Colors.white),
        ),
      );
}
