import 'dart:async';
import 'dart:isolate';
import 'dart:typed_data';
import 'dart:ui';

import 'package:dart_rfb/dart_rfb.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart' hide Image;
import 'package:flutter/services.dart';
import 'package:flutter_rfb/src/child_size_notifier_widget.dart';
import 'package:flutter_rfb/src/extensions/logical_keyboard_key_extensions.dart';
import 'package:flutter_rfb/src/remote_frame_buffer_client_isolate.dart';
import 'package:flutter_rfb/src/remote_frame_buffer_isolate_messages.dart';
import 'package:fpdart/fpdart.dart' hide State;
import 'package:logging/logging.dart';

final Logger _logger = Logger('RemoteFrameBufferWidget');

/// This widget displays the framebuffer associated with the RFB session.
/// On creation, it tries to establish a connection with the remote server
/// in an isolate. On success, it runs the read loop in that isolate.
class RemoteFrameBufferWidget extends StatefulWidget {
  final Option<Widget> _connectingWidget;
  final String _hostName;
  final Option<void Function(Object error)> _onError;
  final Option<String> _password;
  final int _port;

  /// Called when the user presses Ctrl+G while controlling the remote desktop.
  /// The host app typically uses this to leave fullscreen / release control.
  final VoidCallback? onExitInput;

  /// Immediately tries to establish a connection to a remote server at
  /// [hostName]:[port], optionally using [password].
  RemoteFrameBufferWidget({
    super.key,
    final Widget? connectingWidget,
    required final String hostName,
    final void Function(Object error)? onError,
    final String? password,
    final int port = 5900,
    this.onExitInput,
  })  : _connectingWidget = optionOf(connectingWidget),
        _hostName = hostName,
        _onError = optionOf(onError),
        _password = optionOf(password),
        _port = port;

  @override
  State<RemoteFrameBufferWidget> createState() =>
      RemoteFrameBufferWidgetState();
}

@visibleForTesting
class RemoteFrameBufferWidgetState extends State<RemoteFrameBufferWidget> {
  late Timer _clipBoardMonitorTimer;
  Option<ByteData> _frameBuffer = none();
  Option<Image> _image = none();
  Option<Isolate> _isolate = none();
  Option<SendPort> _isolateSendPort = none();
  final ValueNotifier<Size> _sizeValueNotifier = ValueNotifier<Size>(Size.zero);
  Option<StreamSubscription<Object?>> _streamSubscription = none();

  /// Keys currently held down while forwarding, released on exit so the remote
  /// desktop never gets stuck with a dangling modifier.
  final Set<int> _heldKeys = Set<int>();
  bool _keyboardFocused = false;
  final FocusNode _focusNode = FocusNode();

  @override
  Widget build(final BuildContext context) => _frameBuffer
      .flatMap(
        (final ByteData frameBuffer) => frameBuffer.buffer
                .asUint8List(
                  frameBuffer.offsetInBytes,
                  frameBuffer.lengthInBytes,
                )
                .where((final int byte) => byte != 0)
                .isNotEmpty
            ? _image
            : none<Image>(),
      )
      .match(
        _buildConnecting,
        (final Image image) => _buildImage(image: image),
      );

  @override
  void dispose() {
    _releaseHeldKeys();
    _clipBoardMonitorTimer.cancel();
    _streamSubscription.match(
      () {},
      (final StreamSubscription<Object?> subscription) =>
          unawaited(subscription.cancel()),
    );
    _image.match(
      () {},
      (final Image image) => image.dispose(),
    );
    _isolate.match(
      () {},
      (final Isolate isolate) => isolate.kill(),
    );
    RawKeyboard.instance.removeListener(_rawKeyEventListener);
    _focusNode.dispose();
    super.dispose();
  }

  @override
  void initState() {
    super.initState();
    _monitorClipBoard();
    RawKeyboard.instance.addListener(_rawKeyEventListener);
    unawaited(_initAsync());
  }

  Widget _buildConnecting() => widget._connectingWidget.getOrElse(
        () => const Center(
          child: CircularProgressIndicator(),
        ),
      );

  Widget _buildImage({required final Image image}) =>
      SizeTrackingWidget(
        sizeValueNotifier: _sizeValueNotifier,
        child: Focus(
          focusNode: _focusNode,
          onFocusChange: (final bool focused) {
            _keyboardFocused = focused;
            if (!focused) _releaseHeldKeys();
          },
          child: _RfbInputSurface(
            image: image,
            sizeValueNotifier: _sizeValueNotifier,
            sendPort: _isolateSendPort,
            focusNode: _focusNode,
            onExitInput: widget.onExitInput,
          ),
        ),
      );

  void _decodeAndUpdateImage({
    required final ByteData frameBuffer,
    required final RemoteFrameBufferIsolateReceiveMessageFrameBufferUpdate
        message,
  }) =>
      decodeImageFromPixels(
        frameBuffer.buffer.asUint8List(),
        message.frameBufferWidth,
        message.frameBufferHeight,
        PixelFormat.bgra8888,
        (final Image result) {
          if (mounted) {
            setState(
              () {
                _image.match(
                  () {},
                  (final Image image) => image.dispose(),
                );
                _image = some(result);
              },
            );
            _isolateSendPort.match(
              () {},
              (final SendPort sendPort) => sendPort.send(
                const RemoteFrameBufferIsolateSendMessage
                    .frameBufferUpdateRequest(),
              ),
            );
          }
        },
      );

  Task<void> _handleFrameBufferUpdateMessage({
    required final RemoteFrameBufferIsolateReceiveMessageFrameBufferUpdate
        update,
  }) =>
      Task<void>(() async {
        _logger.finer(
          'Received new update message with ${update.update.rectangles.length} rectangles',
        );
        _isolateSendPort = some(update.sendPort);
        if (_frameBuffer.isNone()) {
          _frameBuffer = some(
            ByteData(
              update.frameBufferHeight * update.frameBufferWidth * 4,
            ),
          );
        }
        unawaited(
          _frameBuffer.match(
            () async {},
            (final ByteData frameBuffer) async {
              for (final RemoteFrameBufferClientUpdateRectangle rectangle
                  in update.update.rectangles) {
                await rectangle.encodingType.when(
                  copyRect: () async {
                    final int sourceX = rectangle.byteData.getUint16(0);
                    final int sourceY = rectangle.byteData.getUint16(2);
                    final BytesBuilder bytesBuilder = BytesBuilder();
                    for (int row = 0; row < rectangle.height; row++) {
                      for (int column = 0; column < rectangle.width; column++) {
                        bytesBuilder.add(
                          frameBuffer.buffer.asUint8List(
                            ((sourceY + row) * update.frameBufferWidth +
                                    sourceX +
                                    column) *
                                4,
                            4,
                          ),
                        );
                      }
                    }
                    return (await updateFrameBuffer(
                      frameBuffer: frameBuffer,
                      frameBufferSize: Size(
                        update.frameBufferWidth.toDouble(),
                        update.frameBufferHeight.toDouble(),
                      ),
                      rectangle: rectangle.copyWith(
                        encodingType: const RemoteFrameBufferEncodingType.raw(),
                        byteData: ByteData.sublistView(
                          bytesBuilder.toBytes(),
                        ),
                      ),
                    ).run())
                        .match(
                      (final Object error) =>
                          // ignore: avoid_print
                          print('Error updating frame buffer: $error'),
                      (final _) {},
                    );
                  },
                  raw: () async => (await updateFrameBuffer(
                    frameBuffer: frameBuffer,
                    frameBufferSize: Size(
                      update.frameBufferWidth.toDouble(),
                      update.frameBufferHeight.toDouble(),
                    ),
                    rectangle: rectangle,
                  ).run())
                      .match(
                    (final Object error) =>
                        // ignore: avoid_print
                        print('Error updating frame buffer: $error'),
                    (final _) {},
                  ),
                  unsupported: (final ByteData bytes) async {},
                );
              }
              _decodeAndUpdateImage(
                frameBuffer: frameBuffer,
                message: update,
              );
            },
          ),
        );
      });

  /// Initializes logic that requires to be run asynchronous.
  Future<void> _initAsync() async {
    final ReceivePort receivePort = ReceivePort();
    _streamSubscription = some(
      receivePort.listen(
        (final Object? message) {
          // Error, first is error, second is stacktrace or null
          if (message is List) {
            widget._onError.match(
              () {},
              (final void Function(Object error) onError) =>
                  onError(message.first),
            );
          } else if (message is RemoteFrameBufferIsolateReceiveMessage) {
            message.map(
              clipBoardUpdate: (
                final RemoteFrameBufferIsolateReceiveMessageClipBoardUpdate
                    update,
              ) =>
                  Clipboard.setData(ClipboardData(text: update.text)),
              frameBufferUpdate: (
                final RemoteFrameBufferIsolateReceiveMessageFrameBufferUpdate
                    update,
              ) {
                _handleFrameBufferUpdateMessage(update: update).run();
              },
            );
          }
        },
      ),
    );
    _logger.info('Spawning new isolate for RFB client');
    _isolate = some(
      await Isolate.spawn(
        startRemoteFrameBufferClient,
        RemoteFrameBufferIsolateInitMessage(
          hostName: widget._hostName,
          password: widget._password,
          port: widget._port,
          sendPort: receivePort.sendPort,
        ),
        onError: receivePort.sendPort,
      ),
    );
  }

  void _monitorClipBoard() {
    Option<String> lastClipBoardContent = none();
    _clipBoardMonitorTimer = Timer.periodic(
      const Duration(seconds: 1),
      (final _) async {
        optionOf(await Clipboard.getData(Clipboard.kTextPlain))
            .flatMap((final ClipboardData data) => optionOf(data.text))
            .filter(
              (final String text) => lastClipBoardContent.match(
                () => true,
                (final String lastClipBoardContent) =>
                    lastClipBoardContent != text,
              ),
            )
            .match(
              () {},
              (final String text) => _isolateSendPort.match(
                () {},
                (final SendPort sendPort) {
                  lastClipBoardContent = some(text);
                  sendPort.send(
                    RemoteFrameBufferIsolateSendMessage.clipBoardUpdate(
                      text: text,
                    ),
                  );
                },
              ),
            );
      },
    );
  }

  void _sendKey({required final bool down, required final int key}) =>
      _isolateSendPort.match(
        () {},
        (final SendPort sendPort) => sendPort.send(
          RemoteFrameBufferIsolateSendMessage.keyEvent(down: down, key: key),
        ),
      );

  void _releaseHeldKeys() {
    for (final int key in _heldKeys.toList()) {
      _sendKey(down: false, key: key);
    }
    _heldKeys.clear();
  }

  void _rawKeyEventListener(final RawKeyEvent rawKeyEvent) {
    // Only forward keyboard input while the RFB surface has focus.
    if (!_keyboardFocused) return;

    // Ctrl+G is the host-side "release control / leave fullscreen" hotkey.
    if (rawKeyEvent is RawKeyDownEvent &&
        !rawKeyEvent.repeat &&
        (rawKeyEvent.isControlPressed || rawKeyEvent.isMetaPressed) &&
        rawKeyEvent.logicalKey == LogicalKeyboardKey.keyG) {
      widget.onExitInput?.call();
      return;
    }

    final int key = rawKeyEvent.logicalKey.asXWindowSystemKey();
    if (rawKeyEvent is RawKeyDownEvent) {
      if (rawKeyEvent.repeat) return; // VNC server handles key repeat
      _heldKeys.add(key);
      _sendKey(down: true, key: key);
    } else if (rawKeyEvent is RawKeyUpEvent) {
      _heldKeys.remove(key);
      _sendKey(down: false, key: key);
    }
  }

  /// Updates [frameBuffer] with the given [rectangle]s.
  @visibleForTesting
  static TaskEither<Object, void> updateFrameBuffer({
    required final ByteData frameBuffer,
    required final Size frameBufferSize,
    required final RemoteFrameBufferClientUpdateRectangle rectangle,
  }) =>
      TaskEither<Object, void>.tryCatch(
        () async {
          for (int y = 0; y < rectangle.height; y++) {
            for (int x = 0; x < rectangle.width; x++) {
              final int frameBufferX = rectangle.x + x;
              final int frameBufferY = rectangle.y + y;
              final int pixelBytes =
                  rectangle.byteData.getUint32((y * rectangle.width + x) * 4);
              frameBuffer.setUint32(
                ((frameBufferY * frameBufferSize.width + frameBufferX) * 4)
                    .toInt(),
                pixelBytes,
              );
            }
          }
        },
        (final Object error, final _) => error,
      );
}

/// Captures pointer motion, buttons and scroll over the remote framebuffer and
/// forwards them as RFB pointer events in real time. While the pointer is over
/// the surface, the local cursor is hidden so the remote cursor takes over.
class _RfbInputSurface extends StatefulWidget {
  final Image image;
  final ValueNotifier<Size> sizeValueNotifier;
  final Option<SendPort> sendPort;
  final FocusNode focusNode;
  final VoidCallback? onExitInput;

  const _RfbInputSurface({
    required this.image,
    required this.sizeValueNotifier,
    required this.sendPort,
    required this.focusNode,
    this.onExitInput,
  });

  @override
  State<_RfbInputSurface> createState() => _RfbInputSurfaceState();
}

class _RfbInputSurfaceState extends State<_RfbInputSurface> {
  /// RFB button bitmask: bit0=button1(left), bit1=button2(middle),
  /// bit2=button3(right), bit3=wheel up, bit4=wheel down, ...
  int _buttons = 0;
  bool _inside = false;
  int _lastX = 0;
  int _lastY = 0;

  @override
  void dispose() {
    if (_buttons != 0) _emit(force: true);
    super.dispose();
  }

  int _mapX(final double dx) {
    final double w = widget.sizeValueNotifier.value.width;
    if (w <= 0 || widget.image.width <= 0) return 0;
    return (dx / w * widget.image.width)
        .round()
        .clamp(0, widget.image.width - 1);
  }

  int _mapY(final double dy) {
    final double h = widget.sizeValueNotifier.value.height;
    if (h <= 0 || widget.image.height <= 0) return 0;
    return (dy / h * widget.image.height)
        .round()
        .clamp(0, widget.image.height - 1);
  }

  void _emit({final bool force = false}) {
    if (!force && !_inside) return;
    widget.sendPort.match(
      () {},
      (final SendPort sendPort) => sendPort.send(
        RemoteFrameBufferIsolateSendMessage.pointerEvent(
          button1Down: (_buttons & 1) != 0,
          button2Down: (_buttons & 2) != 0,
          button3Down: (_buttons & 4) != 0,
          button4Down: (_buttons & 8) != 0,
          button5Down: (_buttons & 16) != 0,
          button6Down: (_buttons & 32) != 0,
          button7Down: (_buttons & 64) != 0,
          button8Down: (_buttons & 128) != 0,
          x: _lastX,
          y: _lastY,
        ),
      ),
    );
  }

  /// Convert Flutter's pressed-button bitmask (kPrimaryButton etc.) to the RFB
  /// pointer-event button mask. The wheel bits (4/8) are added transiently by
  /// [_signal] and are not part of Flutter's [buttons].
  int _rfbButtons(final int flutterButtons) {
    int mask = 0;
    if ((flutterButtons & kPrimaryButton) != 0) mask |= 1; // left -> button1
    if ((flutterButtons & kTertiaryButton) != 0) mask |= 2; // middle -> button2
    if ((flutterButtons & kSecondaryButton) != 0) mask |= 4; // right -> button3
    if ((flutterButtons & kBackMouseButton) != 0) mask |= 32; // button6
    if ((flutterButtons & kForwardMouseButton) != 0) mask |= 64; // button7
    return mask;
  }

  void _move(final Offset local, final int flutterButtons) {
    _lastX = _mapX(local.dx);
    _lastY = _mapY(local.dy);
    _buttons = _rfbButtons(flutterButtons) | (_buttons & 24); // keep wheel bits
    _emit();
  }

  void _down(final PointerDownEvent e) {
    widget.focusNode.requestFocus();
    _inside = true;
    _lastX = _mapX(e.localPosition.dx);
    _lastY = _mapY(e.localPosition.dy);
    _buttons = _rfbButtons(e.buttons);
    _emit();
  }

  void _up(final PointerUpEvent e) {
    _lastX = _mapX(e.localPosition.dx);
    _lastY = _mapY(e.localPosition.dy);
    _buttons = _rfbButtons(e.buttons);
    _emit();
  }

  void _signal(final PointerSignalEvent e) {
    if (e is PointerScrollEvent) {
      _lastX = _mapX(e.localPosition.dx);
      _lastY = _mapY(e.localPosition.dy);
      final int wheelBit = e.scrollDelta.dy < 0 ? 8 : 16;
      final int base = _buttons & ~24;
      _buttons = base | wheelBit;
      _emit(force: true);
      _buttons = base;
      _emit(force: true);
    }
  }

  @override
  Widget build(final BuildContext context) => MouseRegion(
        cursor: _inside ? SystemMouseCursors.none : SystemMouseCursors.basic,
        onEnter: (final _) {
          _inside = true;
          widget.focusNode.requestFocus();
        },
        onExit: (final _) {
          _inside = false;
          if (_buttons != 0) {
            _buttons = 0;
            _emit(force: true);
          }
          widget.focusNode.unfocus();
        },
        child: Listener(
          onPointerHover: (final PointerHoverEvent e) =>
              _move(e.localPosition, e.buttons),
          onPointerMove: (final PointerMoveEvent e) =>
              _move(e.localPosition, e.buttons),
          onPointerDown: _down,
          onPointerUp: _up,
          onPointerSignal: _signal,
          child: RawImage(image: widget.image),
        ),
      );
}
