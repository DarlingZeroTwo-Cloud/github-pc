import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:http/http.dart' as http;

/// Go 后端 API 客户端。
/// 应用启动时自动拉起后端进程（bin/github-pc-backend），通过 127.0.0.1:7788 通信。
class Backend {
  Backend._();
  static final Backend instance = Backend._();

  static const port = 7788;
  Process? _proc;

  Future<Uri> _uri(String path, [Map<String, String>? q]) async =>
      Uri(scheme: 'http', host: '127.0.0.1', port: port, path: path, queryParameters: q);

  /// 确保后端在运行；没有就拉起。
  Future<bool> ensureRunning() async {
    // 已在运行？
    for (int i = 0; i < 3; i++) {
      if (await _ping()) return true;
      await Future.delayed(const Duration(milliseconds: 400));
    }
    await _spawn();
    for (int i = 0; i < 25; i++) {
      if (await _ping()) return true;
      await Future.delayed(const Duration(milliseconds: 400));
    }
    return false;
  }

  Future<bool> _ping() async {
    try {
      final r = await http.get(await _uri('/api/ping')).timeout(const Duration(seconds: 2));
      return r.statusCode == 200;
    } catch (_) {
      return false;
    }
  }

  Future<void> _spawn() async {
    if (_proc != null) return;
    final exeDir = File(Platform.resolvedExecutable).parent.path;
    final candidates = [
      '$exeDir/bin/github-pc-backend', // 生产布局
      '${Directory.current.path}/../backend/github-pc-backend', // 本地构建布局
      '/tmp/github-pc-backend', // 开发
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
      // 给后端一点启动时间
      await Future.delayed(const Duration(milliseconds: 600));
    } catch (_) {}
  }

  Future<Map<String, dynamic>> _post(String path, Map<String, dynamic> body) async {
    final r = await http.post(await _uri(path),
        headers: {'Content-Type': 'application/json'}, body: jsonEncode(body));
    return _decode(r);
  }

  Future<Map<String, dynamic>> _get(String path, [Map<String, String>? q]) async {
    final r = await http.get(await _uri(path, q));
    return _decode(r);
  }

  Map<String, dynamic> _decode(http.Response r) {
    final data = jsonDecode(utf8.decode(r.bodyBytes)) as Map<String, dynamic>;
    if (r.statusCode >= 400) {
      throw BackendError(data['error']?.toString() ?? '请求失败 (HTTP ${r.statusCode})');
    }
    return data;
  }

  // ---- 业务 API ----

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

  Future<Map<String, dynamic>> netStatus() => _get('/api/net/status');
}

class BackendError implements Exception {
  final String message;
  BackendError(this.message);
  @override
  String toString() => message;
}
