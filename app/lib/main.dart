import 'dart:io';

import 'package:flutter/material.dart';
import 'package:window_manager/window_manager.dart';

import 'pages/home_page.dart';
import 'pages/login_page.dart';
import 'services/backend.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  await windowManager.ensureInitialized();
  await windowManager.waitUntilReadyToShow(
    const WindowOptions(
      title: 'GitHub PC',
      minimumSize: Size(1024, 660),
      size: Size(1260, 800),
      center: true,
      backgroundColor: Colors.white,
      titleBarStyle: TitleBarStyle.normal,
    ),
    () async {
      await windowManager.show();
      await windowManager.focus();
    },
  );
  Backend.instance.ensureRunning();
  runApp(const GitHubPCApp());
}

class GitHubPCApp extends StatelessWidget {
  const GitHubPCApp({super.key});

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'GitHub PC',
      debugShowCheckedModeBanner: false,
      theme: ThemeData(
        useMaterial3: true,
        brightness: Brightness.light,
        colorScheme: ColorScheme.fromSeed(
          seedColor: const Color(0xFF0969DA),
          brightness: Brightness.light,
          surface: Colors.white,
        ),
        scaffoldBackgroundColor: Colors.white,
        dividerColor: const Color(0xFFD0D7DE),
        filledButtonTheme: FilledButtonThemeData(
          style: FilledButton.styleFrom(
            backgroundColor: const Color(0xFF0969DA),
            shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
            minimumSize: const Size(96, 36),
            textStyle: const TextStyle(fontSize: 13.5, fontWeight: FontWeight.w600),
          ),
        ),
        outlinedButtonTheme: OutlinedButtonThemeData(
          style: OutlinedButton.styleFrom(
            shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
          ),
        ),
        inputDecorationTheme: InputDecorationTheme(
          border: const OutlineInputBorder(),
          contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
        ),
        snackBarTheme: const SnackBarThemeData(
          behavior: SnackBarBehavior.floating,
          backgroundColor: Color(0xFF24292F),
        ),
      ),
      home: const AppRoot(),
    );
  }
}

/// 统一管理登录态；启动时若有保存的 Key 则自动恢复登录。
class AppRoot extends StatefulWidget {
  const AppRoot({super.key});
  @override
  State<AppRoot> createState() => _AppRootState();
}

class _AppRootState extends State<AppRoot> {
  String? _user;
  bool _checking = true;

  @override
  void initState() {
    super.initState();
    _tryRestore();
  }

  static String savedKey() {
    final f = File('${Platform.environment['HOME'] ?? '.'}/.github-pc/credentials.key');
    if (!f.existsSync()) return '';
    return f.readAsStringSync().trim();
  }

  Future<void> _tryRestore() async {
    await Backend.instance.ensureRunning();
    final key = savedKey();
    if (key.isEmpty) {
      if (mounted) setState(() => _checking = false);
      return;
    }
    try {
      final u = await Backend.instance.login(key);
      if (!mounted) return;
      setState(() {
        _user = u;
        _checking = false;
      });
    } catch (_) {
      if (mounted) setState(() => _checking = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    if (_checking) {
      return const Scaffold(body: Center(child: CircularProgressIndicator(strokeWidth: 2)));
    }
    if (_user != null) {
      return HomePage(user: _user!, onLogout: () => setState(() => _user = null));
    }
    return LoginPage(onLoggedIn: (u) => setState(() => _user = u));
  }
}
