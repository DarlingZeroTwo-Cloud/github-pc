import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:http/http.dart' as http;

/// Go 后端 API 客户端（127.0.0.1:7788）。
class Backend {
  Backend._();
  static final Backend instance = Backend._();

  static const port = 7788;
  Process? _proc;

  Uri _uri(String path, [Map<String, String>? q]) =>
      Uri(scheme: 'http', host: '127.0.0.1', port: port, path: path, queryParameters: q);

  Future<bool> ensureRunning() async {
    for (int i = 0; i < 3; i++) {
      if (await _ping()) return true;
      await Future.delayed(const Duration(milliseconds: 300));
    }
    await _spawn();
    for (int i = 0; i < 30; i++) {
      if (await _ping()) return true;
      await Future.delayed(const Duration(milliseconds: 300));
    }
    return false;
  }

  Future<bool> _ping() async {
    try {
      final r = await http.get(_uri('/api/ping')).timeout(const Duration(seconds: 2));
      return r.statusCode == 200;
    } catch (_) {
      return false;
    }
  }

  Future<void> _spawn() async {
    if (_proc != null) return;
    final exeDir = File(Platform.resolvedExecutable).parent.path;
    final home = Platform.environment['HOME'] ?? '.';
    final candidates = [
      '$exeDir/bin/github-pc-backend',
      '$home/.github-pc/bin/github-pc-backend',
      '${Directory.current.path}/../backend/github-pc-backend',
    ];
    String? binPath;
    for (final c in candidates) {
      if (File(c).existsSync()) {
        binPath = c;
        break;
      }
    }
    if (binPath == null) return;
    try {
      _proc = await Process.start(binPath, [], mode: ProcessStartMode.detached);
      await Future.delayed(const Duration(milliseconds: 500));
    } catch (_) {}
  }

  Future<Map<String, dynamic>> _post(String path, Map<String, dynamic> body) async {
    final r = await http.post(_uri(path),
        headers: {'Content-Type': 'application/json'}, body: jsonEncode(body));
    return _decode(r);
  }

  Future<Map<String, dynamic>> _get(String path, [Map<String, String>? q]) async {
    final r = await http.get(_uri(path, q));
    return _decode(r);
  }

  Map<String, dynamic> _decode(http.Response r) {
    Map<String, dynamic> data;
    try {
      data = jsonDecode(utf8.decode(r.bodyBytes)) as Map<String, dynamic>;
    } catch (_) {
      throw BackendError('后端返回了无法解析的响应（HTTP ${r.statusCode}）', []);
    }
    if (r.statusCode >= 400) {
      final errs = (data['errors'] as List?)?.map((e) => e.toString()).toList() ?? [];
      final msg = data['error']?.toString() ?? '请求失败 (HTTP ${r.statusCode})';
      throw BackendError(msg, errs.isEmpty ? [msg] : errs);
    }
    return data;
  }

  Future<String> login(String key) async {
    final d = await _post('/api/login', {'key': key});
    return d['user'] as String;
  }

  Future<List<Map<String, dynamic>>> listRepos() async {
    final d = await _get('/api/repos');
    return (d['repos'] as List).cast<Map<String, dynamic>>();
  }

  Future<String> createRepo(String name) async {
    final d = await _post('/api/repos', {'name': name});
    return d['full_name'] as String;
  }

  Future<void> startVM(String repo, String os, int keepaliveMinutes) async {
    await _post('/api/vm/start', {
      'repo': repo,
      'os': os,
      'keepalive_minutes': keepaliveMinutes,
    });
  }

  Future<void> stopVM(String repo) => _post('/api/vm/stop', {'repo': repo});

  Future<Map<String, dynamic>> vmStatus(String repo) =>
      _get('/api/vm/status', {'repo': repo});

  Future<Map<String, dynamic>> vmList() => _get('/api/vm/list');

  Future<Map<String, dynamic>> diagnose() => _get('/api/diagnose');

  Future<Map<String, dynamic>> netStatus() => _get('/api/net/status');

  /// 自动部署并拉起 CrossDesk 客户端，填入 ID + 密码直连远端桌面
  Future<Map<String, dynamic>> launchCrossDesk(String id, String password) =>
      _post('/api/crossdesk/launch', {'id': id, 'password': password});

  /// 经 Tailscale SOCKS5 转发拉起 xfreerdp 连接 Windows RDP 桌面
  Future<Map<String, dynamic>> launchRDP(String host, int port, String user, String password) =>
      _post('/api/rdp/launch', {
        'host': host, 'port': port, 'username': user, 'password': password,
      });
}

class BackendError implements Exception {
  final String message;
  final List<String> errors;
  BackendError(this.message, this.errors);
  @override
  String toString() => message;
}
