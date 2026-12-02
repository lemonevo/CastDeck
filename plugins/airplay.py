# Copyright (c) 2026 by Macast-RTX-Edition contributors.
# Licensed under GNU GPL v3 or later.
#
# AirPlay Protocol Plugin (backed by UxPlay)
#
# Supports AirPlay screen mirroring, AirPlay audio (ALAC), and non-Mirror HLS
# video streaming from iPhone, iPad, and Mac while keeping standard DLNA
# casting active at the same time (or running in parallel alongside another
# primary protocol such as Bilibili NVA).
#
# Macast Metadata
# <macast.title>AirPlay 投屏（镜像与视频）</macast.title>
# <macast.protocol>AirPlayProtocol</macast.protocol>
# <macast.platform>darwin,win32,linux</macast.platform>
# <macast.version>0.32</macast.version>
# <macast.host_version>0.7</macast.host_version>
# <macast.author>lemonevo</macast.author>
# <macast.desc>AirPlay 隔空播放接收插件（基于 UxPlay）：支持 iPhone/iPad/Mac 屏幕镜像、AirPlay 音频与 HLS 视频投屏，支持与 DLNA / B 站投屏并行运行，带独立设备 MAC、自动避让端口冲突、macOS 关窗与网络切换自动重置。需本机安装 uxplay。</macast.desc>

import atexit
import hashlib
import logging
import os
import re
import shlex
import shutil
import socket
import subprocess
import sys
import threading
import time

import cherrypy

from macast.protocol import DLNAProtocol
from macast.utils import SETTING_DIR, Setting

logger = logging.getLogger("AirPlayProtocol")
logger.setLevel(logging.INFO)

try:
    os.makedirs(SETTING_DIR, exist_ok=True)
    _airplay_log_path = os.path.join(SETTING_DIR, 'airplay-plugin.log')
    if not any(getattr(h, 'baseFilename', '') == _airplay_log_path for h in logger.handlers):
        _airplay_handler = logging.FileHandler(_airplay_log_path, encoding='utf-8')
        _airplay_handler.setFormatter(
            logging.Formatter('%(asctime)s %(levelname)s %(message)s'))
        logger.addHandler(_airplay_handler)
except Exception as _log_error:
    print('airplay plugin log setup failed:', _log_error)

MAX_CONSECUTIVE_FAILURES = 3
QUICK_EXIT_SECONDS = 5.0
RESTART_BACKOFF_SECONDS = 2.0
TERMINATE_TIMEOUT_SECONDS = 3.0
NOTIFY_COOLDOWN_SECONDS = 4.0
WINDOW_RECYCLE_DELAY_SECONDS = 1.2
NETWORK_WATCH_INTERVAL_SECONDS = 5.0
DEFAULT_AIRPLAY_PORT_CANDIDATES = (7200, 7210, 7220, 7300, 7400)
MAC_PATTERN = re.compile(r'^[0-9a-fA-F]{2}(:[0-9a-fA-F]{2}){5}$')


def _sanitize_device_name(name):
    """Strip control characters so the AirPlay server name is safe for CLI/mDNS."""
    cleaned = ''.join(ch for ch in str(name or '') if ch >= ' ' and ch != '\x7f').strip()
    return cleaned or 'Macast AirPlay'


def _candidate_uxplay_paths(platform_name=None):
    """Return common platform-specific locations where uxplay may be installed."""
    plat = platform_name or sys.platform
    if plat == 'darwin':
        return [
            '/opt/homebrew/bin/uxplay',
            '/usr/local/bin/uxplay',
            '/opt/local/bin/uxplay',
        ]
    if plat == 'win32':
        paths = [
            r'C:\msys64\ucrt64\bin\uxplay.exe',
            r'C:\msys64\mingw64\bin\uxplay.exe',
        ]
        local_app_data = os.environ.get('LOCALAPPDATA')
        if local_app_data:
            paths.append(os.path.join(local_app_data, 'Programs', 'UxPlay', 'uxplay.exe'))
        program_files = os.environ.get('PROGRAMFILES')
        if program_files:
            paths.append(os.path.join(program_files, 'UxPlay', 'uxplay.exe'))
        return paths
    return [
        '/usr/bin/uxplay',
        '/usr/local/bin/uxplay',
        '/snap/bin/uxplay',
    ]


def find_uxplay_binary(configured_path=None, platform_name=None):
    """Locate the uxplay executable across PATH and common install directories."""
    candidates = []
    if configured_path:
        candidates.append(os.path.expanduser(str(configured_path).strip()))
    env_path = os.environ.get('UXPLAY_PATH', '').strip()
    if env_path:
        candidates.append(os.path.expanduser(env_path))

    for path in candidates:
        if path and os.path.isfile(path) and os.access(path, os.X_OK):
            return path

    in_path = shutil.which('uxplay')
    if in_path:
        return in_path

    for path in _candidate_uxplay_paths(platform_name):
        if os.path.isfile(path) and os.access(path, os.X_OK):
            return path

    return None


def _install_hint(platform_name=None):
    plat = platform_name or sys.platform
    if plat == 'darwin':
        return '未找到 uxplay。请先安装 UxPlay（如 brew install uxplay），或在高级设置中指定 AirPlay_UxPlayPath。'
    if plat == 'win32':
        return '未找到 uxplay.exe。请先安装 UxPlay 并加入 PATH，或在高级设置中指定 AirPlay_UxPlayPath。'
    return '未找到 uxplay。请先通过包管理器安装（如 sudo apt install uxplay），或在高级设置中指定 AirPlay_UxPlayPath。'


def _parse_extra_args(raw_args):
    """Accept either a list of strings or a shell-style argument string."""
    if not raw_args:
        return []
    if isinstance(raw_args, list):
        return [str(arg) for arg in raw_args if str(arg).strip()]
    if isinstance(raw_args, str):
        try:
            return shlex.split(raw_args)
        except ValueError:
            logger.warning('Invalid AirPlay_ExtraArgs syntax, ignoring: %s', raw_args)
            return []
    return []


def _is_valid_mac(value):
    return bool(MAC_PATTERN.match(str(value or '').strip()))


def _derive_local_mac(seed_text):
    """Derive a stable locally-administered unicast MAC address distinct from host NIC."""
    seed = 'macast-rtx-airplay:' + str(seed_text or 'Macast AirPlay')
    digest = hashlib.sha256(seed.encode('utf-8')).digest()
    first_octet = (digest[0] | 0x02) & 0xFE
    octets = [first_octet, digest[1], digest[2], digest[3], digest[4], digest[5]]
    return ':'.join('{:02x}'.format(b) for b in octets)


def _has_cli_flag(args, flag):
    return any(str(arg).strip() == flag for arg in (args or []))


def _is_dynamic_port_setting(raw_port):
    if raw_port is None or raw_port == '':
        return False
    if isinstance(raw_port, int):
        return raw_port == 0
    return str(raw_port).strip().lower() in ('dynamic', 'random', '0', 'off', 'false')


def _parse_port_value(raw_port):
    if raw_port is None or raw_port == '' or _is_dynamic_port_setting(raw_port):
        return None
    if isinstance(raw_port, str) and raw_port.strip().lower() == 'auto':
        return None
    try:
        port = int(raw_port)
    except (TypeError, ValueError):
        return None
    if 1024 <= port <= 65533:
        return port
    return None


def build_uxplay_command(
    binary_path,
    settings=None,
    friendly_name=None,
    enable_hls=None,
    enable_nofreeze=None,
    port=None,
    platform_name=None,
):
    """Build the uxplay command-line arguments from Macast settings."""
    cfg = settings if isinstance(settings, dict) else {}
    plat = platform_name or sys.platform
    extra_args = _parse_extra_args(cfg.get('AirPlay_ExtraArgs'))
    device_name = _sanitize_device_name(
        cfg.get('AirPlay_DeviceName') or friendly_name or 'Macast AirPlay'
    )
    cmd = [binary_path, '-n', device_name]

    if cfg.get('AirPlay_NoHostname', True):
        cmd.append('-nh')

    # On macOS, advertising the host's hardware MAC collides with macOS's own
    # AirPlay identity/Receiver and causes LAN iOS clients to fail connecting.
    # Use a stable locally-administered MAC by default on darwin.
    if not _has_cli_flag(extra_args, '-m'):
        configured_mac = str(cfg.get('AirPlay_MAC', '') or '').strip()
        if _is_valid_mac(configured_mac):
            cmd.extend(['-m', configured_mac.lower()])
        elif cfg.get('AirPlay_DistinctMAC', plat == 'darwin'):
            cmd.extend(['-m', _derive_local_mac(device_name)])

    # Pin a deterministic 3-port TCP/UDP block when requested so firewalls and
    # LAN clients work reliably without colliding with macOS port 7000/7100.
    if not _has_cli_flag(extra_args, '-p'):
        resolved_port = _parse_port_value(port if port is not None else cfg.get('AirPlay_Port'))
        if resolved_port is not None:
            cmd.extend(['-p', str(resolved_port)])

    use_hls = cfg.get('AirPlay_EnableHLS', True) if enable_hls is None else bool(enable_hls)
    if use_hls:
        cmd.append('-hls')

    if cfg.get('AirPlay_NoHold', True):
        cmd.append('-nohold')

    use_nofreeze = cfg.get('AirPlay_NoFreeze', True) if enable_nofreeze is None else bool(enable_nofreeze)
    if use_nofreeze:
        cmd.append('-nofreeze')

    # Request 60fps by default for smoother iPhone/Mac screen mirroring
    fps_raw = cfg.get('AirPlay_FPS', 60)
    try:
        fps = int(fps_raw)
    except (TypeError, ValueError):
        fps = 60
    if 0 < fps < 256:
        cmd.extend(['-fps', str(fps)])

    # UxPlay's default timestamp vsync can drop frames on macOS GStreamer;
    # disable vsync by default on darwin unless explicitly overridden
    # (set AirPlay_Vsync to 'default' to use uxplay's timestamp sync).
    default_vsync = 'no' if plat == 'darwin' else ''
    vsync = str(cfg.get('AirPlay_Vsync', default_vsync) or '').strip()
    if vsync and vsync.lower() != 'default':
        cmd.extend(['-vsync', vsync])

    video_sink = str(cfg.get('AirPlay_VideoSink', '') or '').strip()
    if video_sink:
        cmd.extend(['-vs', video_sink])

    resolution = str(cfg.get('AirPlay_Resolution', '') or '').strip()
    if resolution:
        cmd.extend(['-s', resolution])

    cmd.extend(extra_args)
    return cmd


def _output_indicates_unsupported_option(lines, option_name):
    """Detect older uxplay versions that reject a specific CLI option."""
    joined = '\n'.join(lines).lower()
    token = option_name.lower().lstrip('-')
    if option_name.lower() not in joined and token not in joined:
        return False
    return any(marker in joined for marker in (
        'unknown option',
        'unrecognized option',
        'invalid option',
        'usage:',
    ))


def _output_indicates_unsupported_hls(lines):
    """Detect older uxplay versions that reject the -hls flag."""
    return _output_indicates_unsupported_option(lines, '-hls')


def _output_indicates_unsupported_nofreeze(lines):
    """Detect older uxplay versions that reject the -nofreeze flag."""
    return _output_indicates_unsupported_option(lines, '-nofreeze')


def _output_indicates_port_conflict(lines):
    """Detect port binding conflicts (e.g. macOS built-in AirPlay Receiver)."""
    joined = '\n'.join(lines).lower()
    return any(token in joined for token in (
        'address already in use',
        'bind failed',
        'failed to bind',
        'cannot bind',
        'error binding',
    ))


def _parse_uxplay_event(line):
    """Extract high-level connection and video-window events from a uxplay log line."""
    lowered = str(line or '').lower()
    if not lowered:
        return None
    if (
        'output window was closed' in lowered
        or 'window was closed' in lowered
        or 'no video renderer' in lowered
        or 'gstreamer error (video)' in lowered
    ):
        return 'window_closed'
    if 'starting mirroring' in lowered or 'raop_rtp_mirror starting' in lowered:
        return 'mirror_connected'
    if 'stopping mirroring' in lowered or 'raop_rtp_mirror stopping' in lowered:
        return 'mirror_disconnected'
    if 'connection closed' in lowered or 'client disconnected' in lowered:
        return 'disconnected'
    if 'accepted' in lowered and 'client' in lowered:
        return 'connected'
    return None


def _is_tcp_port_in_use(port, host='127.0.0.1'):
    """Best-effort check for whether a local TCP port is already listening (IPv4/IPv6)."""
    targets = [(socket.AF_INET, host)]
    if host == '127.0.0.1':
        targets.append((socket.AF_INET6, '::1'))
    for family, addr in targets:
        sock = None
        try:
            sock = socket.socket(family, socket.SOCK_STREAM)
            sock.settimeout(0.25)
            if sock.connect_ex((addr, port)) == 0:
                return True
        except OSError:
            continue
        finally:
            if sock is not None:
                sock.close()
    return False


def _is_port_block_available(base_port, count=3):
    """Check whether consecutive TCP and UDP ports [base_port, base_port + count) are free."""
    sockets = []
    try:
        for offset in range(count):
            port = base_port + offset
            for sock_type in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
                sock = socket.socket(socket.AF_INET, sock_type)
                sock.bind(('0.0.0.0', port))
                sockets.append(sock)
        return True
    except OSError:
        return False
    finally:
        for sock in sockets:
            try:
                sock.close()
            except OSError:
                pass


def _find_free_port_block(candidates=DEFAULT_AIRPLAY_PORT_CANDIDATES, exclude=None):
    """Find a free 3-port TCP/UDP block avoiding macOS AirPlay Receiver ports (7000/7100)."""
    excluded = set(exclude or ())
    for base_port in candidates:
        if base_port in excluded:
            continue
        if _is_port_block_available(base_port, count=3):
            return base_port
    for base_port in candidates:
        if base_port not in excluded:
            return base_port
    return None


def _port_conflict_hint(platform_name=None):
    plat = platform_name or sys.platform
    if plat == 'darwin':
        return 'AirPlay 端口被占用：请检查「系统设置 → 通用 → 隔空投送与接力 → 隔空播放接收器」，或在高级设置中修改 AirPlay_Port。'
    return 'AirPlay 端口被占用：请检查是否已有其他 AirPlay 接收端运行，或在高级设置中修改 AirPlay_Port。'


def _snapshot_lan_ips():
    """Return current LAN IP snapshot from Setting.get_ip(), or None if unavailable."""
    getter = getattr(Setting, 'get_ip', None)
    if not callable(getter):
        return None
    try:
        ips = getter()
        if not ips:
            return frozenset()
        return frozenset(ips)
    except Exception:
        return None


class AirPlayProtocol(DLNAProtocol):
    """AirPlay receiver protocol backed by UxPlay, supporting standalone or parallel mode."""

    supports_parallel = True

    def __init__(self):
        super(AirPlayProtocol, self).__init__()
        self._airplay_lock = threading.Lock()
        self._stop_event = threading.Event()
        self._uxplay_process = None
        self._monitor_thread = None
        self._network_watch_thread = None
        self._hls_fallback_used = False
        self._nofreeze_fallback_used = False
        self._airplay_active = False
        self._last_event_notify = {}
        self._recycle_requested = False
        self._mirror_session_seen = False
        self._recycle_timer = None
        atexit.register(self._terminate_uxplay)

    def _get_settings(self):
        try:
            Setting.load()
            return dict(Setting.setting) if isinstance(Setting.setting, dict) else {}
        except Exception:
            return {}

    def _build_popen_kwargs(self):
        env = Setting.get_system_env()
        if sys.platform == 'darwin':
            current_path = env.get('PATH', '')
            extra_dirs = ['/opt/homebrew/bin', '/usr/local/bin']
            missing = [d for d in extra_dirs if d not in current_path.split(':')]
            if missing:
                env['PATH'] = ':'.join(missing + ([current_path] if current_path else []))

        # UxPlay aborts with an assertion (lang_system.empty()) when no locale is
        # exported, which is the default for GUI apps started from Finder.
        if not any(env.get(key) for key in ('LANGUAGE', 'LC_ALL', 'LC_MESSAGES', 'LANG')):
            env['LANG'] = 'en_US.UTF-8'

        kwargs = {
            'stdin': subprocess.DEVNULL,
            'stdout': subprocess.PIPE,
            'stderr': subprocess.STDOUT,
            'env': env,
            'text': True,
            'encoding': 'utf-8',
            'errors': 'replace',
            'bufsize': 1,
        }
        if sys.platform == 'win32' and hasattr(subprocess, 'CREATE_NO_WINDOW'):
            kwargs['creationflags'] = subprocess.CREATE_NO_WINDOW
        return kwargs

    def _cancel_recycle_timer(self):
        with self._airplay_lock:
            timer = self._recycle_timer
            self._recycle_timer = None
        if timer is not None:
            timer.cancel()

    def _request_recycle(self, reason):
        """Cleanly restart uxplay to reset macOS video-window or network state."""
        if self._stop_event.is_set():
            return
        logger.info('Recycling uxplay (%s)', reason)
        self._recycle_requested = True
        self._terminate_uxplay()

    def _schedule_recycle(self, reason, delay=WINDOW_RECYCLE_DELAY_SECONDS):
        self._cancel_recycle_timer()
        if self._stop_event.is_set():
            return
        timer = threading.Timer(delay, self._request_recycle, args=(reason,))
        timer.daemon = True
        with self._airplay_lock:
            self._recycle_timer = timer
        timer.start()

    def _watch_network_changes(self):
        """Restart uxplay automatically when the host switches Wi-Fi/LAN networks."""
        last_ips = _snapshot_lan_ips()
        if last_ips is None:
            return
        while not self._stop_event.wait(NETWORK_WATCH_INTERVAL_SECONDS):
            if not (self._airplay_active or self.running):
                break
            current_ips = _snapshot_lan_ips()
            if current_ips is None:
                continue
            if current_ips != last_ips:
                logger.info('Detected LAN IP change: %s -> %s', last_ips, current_ips)
                last_ips = current_ips
                if current_ips:
                    self._notify_event_throttled('network', '检测到网络切换，已自动刷新 AirPlay 服务')
                    self._request_recycle('network IP changed')

    def _start_airplay_worker(self):
        with self._airplay_lock:
            if self._monitor_thread is not None and self._monitor_thread.is_alive():
                return
            self._airplay_active = True
            self._stop_event.clear()
            self._hls_fallback_used = False
            self._nofreeze_fallback_used = False
            self._recycle_requested = False
            self._mirror_session_seen = False
            self._monitor_thread = threading.Thread(
                target=self._monitor_uxplay,
                name='AIRPLAY_UXPLAY_THREAD',
                daemon=True,
            )
            self._monitor_thread.start()
            self._network_watch_thread = threading.Thread(
                target=self._watch_network_changes,
                name='AIRPLAY_NETWATCH_THREAD',
                daemon=True,
            )
            self._network_watch_thread.start()

    def _stop_airplay_worker(self):
        self._airplay_active = False
        self._stop_event.set()
        self._cancel_recycle_timer()
        self._terminate_uxplay()
        for thread in (self._monitor_thread, self._network_watch_thread):
            if thread is not None and thread.is_alive() and thread is not threading.current_thread():
                thread.join(timeout=TERMINATE_TIMEOUT_SECONDS + 1.0)
        self._monitor_thread = None
        self._network_watch_thread = None

    def start_companion(self):
        """Start only the AirPlay receiver when running alongside another primary protocol."""
        logger.info('Starting AirPlay in parallel companion mode')
        self._start_airplay_worker()

    def stop_companion(self):
        """Stop only the AirPlay receiver without touching the primary protocol."""
        logger.info('Stopping AirPlay companion mode')
        self._stop_airplay_worker()

    def start(self):
        super(AirPlayProtocol, self).start()
        self._start_airplay_worker()

    def stop(self):
        self._stop_airplay_worker()
        super(AirPlayProtocol, self).stop()

    def _terminate_uxplay(self):
        with self._airplay_lock:
            proc = self._uxplay_process
            self._uxplay_process = None
        if proc is None:
            return
        try:
            if proc.poll() is None:
                logger.info('Stopping uxplay (pid=%s)', proc.pid)
                proc.terminate()
                try:
                    proc.wait(timeout=TERMINATE_TIMEOUT_SECONDS)
                except subprocess.TimeoutExpired:
                    logger.warning('uxplay did not exit in time, killing (pid=%s)', proc.pid)
                    proc.kill()
                    proc.wait(timeout=1.0)
        except Exception:
            logger.exception('Failed to stop uxplay cleanly')

    def _notify(self, title, message):
        try:
            cherrypy.engine.publish('app_notify', title, message)
        except Exception:
            logger.debug('Notification skipped: %s - %s', title, message)

    def _notify_event_throttled(self, event_key, message):
        now = time.monotonic()
        last = self._last_event_notify.get(event_key, 0.0)
        if now - last < NOTIFY_COOLDOWN_SECONDS:
            return
        self._last_event_notify[event_key] = now
        self._notify('AirPlay 投屏', message)

    def _handle_uxplay_line(self, line, auto_recycle=False):
        event = _parse_uxplay_event(line)
        if event == 'mirror_connected':
            self._mirror_session_seen = True
            self._cancel_recycle_timer()
            self._notify_event_throttled('connect', '设备已连接（AirPlay 屏幕镜像）')
        elif event == 'connected':
            self._notify_event_throttled('connect', '设备已连接（AirPlay）')
        elif event == 'window_closed':
            self._notify_event_throttled('disconnect', 'AirPlay 投屏窗口已关闭，正在重置接收端')
            if auto_recycle:
                self._request_recycle('video window closed or renderer error')
        elif event == 'mirror_disconnected':
            self._notify_event_throttled('disconnect', 'AirPlay 投屏已断开')
            if auto_recycle:
                self._schedule_recycle('mirror session stopped')
        elif event == 'disconnected':
            self._notify_event_throttled('disconnect', 'AirPlay 投屏已断开')
            if auto_recycle and self._mirror_session_seen:
                self._schedule_recycle('mirror client disconnected')

    def _resolve_airplay_port(self, settings, failed_ports):
        extra_args = _parse_extra_args(settings.get('AirPlay_ExtraArgs'))
        if _has_cli_flag(extra_args, '-p'):
            return None, False
        raw_port = settings.get('AirPlay_Port')
        if _is_dynamic_port_setting(raw_port):
            return None, False
        configured = _parse_port_value(raw_port)
        if configured is not None:
            return configured, False
        auto_port = _find_free_port_block(exclude=failed_ports)
        return auto_port, auto_port is not None

    def _monitor_uxplay(self):
        settings = self._get_settings()
        binary = find_uxplay_binary(settings.get('AirPlay_UxPlayPath'))
        if not binary:
            hint = _install_hint()
            logger.error(hint)
            self._notify('AirPlay 投屏', hint)
            return

        enable_hls = bool(settings.get('AirPlay_EnableHLS', True))
        enable_nofreeze = bool(settings.get('AirPlay_NoFreeze', True))
        consecutive_failures = 0
        failed_ports = set()

        while not self._stop_event.is_set() and (self._airplay_active or self.running):
            settings = self._get_settings()
            friendly_name = Setting.get_friendly_name()
            auto_recycle = bool(
                settings.get('AirPlay_AutoRestartOnClose', sys.platform == 'darwin')
            )
            self._mirror_session_seen = False
            self._recycle_requested = False
            self._cancel_recycle_timer()

            selected_port, is_auto_port = self._resolve_airplay_port(settings, failed_ports)
            cmd = build_uxplay_command(
                binary,
                settings=settings,
                friendly_name=friendly_name,
                enable_hls=enable_hls,
                enable_nofreeze=enable_nofreeze,
                port=selected_port,
            )
            logger.info(
                'Starting uxplay (port=%s, auto_port=%s): %s',
                selected_port if selected_port is not None else 'dynamic/custom',
                is_auto_port,
                cmd,
            )
            start_time = time.monotonic()
            recent_lines = []

            try:
                proc = subprocess.Popen(cmd, **self._build_popen_kwargs())
            except OSError as exc:
                logger.error('Failed to launch uxplay: %s', exc)
                self._notify('AirPlay 投屏', '无法启动 uxplay（{}），请检查安装与权限。'.format(exc))
                return

            with self._airplay_lock:
                if self._stop_event.is_set():
                    self._uxplay_process = proc
                    break
                self._uxplay_process = proc

            try:
                if proc.stdout is not None:
                    for raw_line in proc.stdout:
                        line = raw_line.rstrip()
                        if not line:
                            continue
                        logger.info('[uxplay] %s', line)
                        self._handle_uxplay_line(line, auto_recycle=auto_recycle)
                        recent_lines.append(line)
                        if len(recent_lines) > 30:
                            recent_lines.pop(0)
            except Exception:
                logger.exception('Error reading uxplay output')
            finally:
                self._cancel_recycle_timer()
                returncode = proc.wait()
                with self._airplay_lock:
                    if self._uxplay_process is proc:
                        self._uxplay_process = None

            if self._stop_event.is_set() or not (self._airplay_active or self.running):
                break

            if self._recycle_requested:
                self._recycle_requested = False
                consecutive_failures = 0
                logger.info('Recycled uxplay cleanly for next AirPlay session')
                continue

            runtime = time.monotonic() - start_time
            logger.warning('uxplay exited unexpectedly (code=%s, runtime=%.1fs)', returncode, runtime)

            if enable_hls and not self._hls_fallback_used and runtime < QUICK_EXIT_SECONDS:
                if _output_indicates_unsupported_hls(recent_lines):
                    logger.warning('Current uxplay version does not support -hls; retrying without -hls')
                    enable_hls = False
                    self._hls_fallback_used = True
                    continue

            if enable_nofreeze and not self._nofreeze_fallback_used and runtime < QUICK_EXIT_SECONDS:
                if _output_indicates_unsupported_nofreeze(recent_lines):
                    logger.warning('Current uxplay version does not support -nofreeze; retrying without -nofreeze')
                    enable_nofreeze = False
                    self._nofreeze_fallback_used = True
                    continue

            if _output_indicates_port_conflict(recent_lines):
                if is_auto_port and selected_port is not None:
                    failed_ports.add(selected_port)
                    next_port = _find_free_port_block(exclude=failed_ports)
                    if next_port is not None:
                        logger.warning(
                            'AirPlay port %s conflicted; retrying with port %s',
                            selected_port,
                            next_port,
                        )
                        continue
                msg = _port_conflict_hint()
                logger.error('Port conflict detected: %s', msg)
                self._notify('AirPlay 投屏', msg)
                break

            if runtime < QUICK_EXIT_SECONDS:
                consecutive_failures += 1
            else:
                consecutive_failures = 1

            if consecutive_failures >= MAX_CONSECUTIVE_FAILURES:
                msg = 'uxplay 连续启动失败，已停止重试（详情见 airplay-plugin.log；macOS 请确认防火墙允许 uxplay 传入连接且未与系统隔空播放接收器冲突）。'
                logger.error(msg)
                self._notify('AirPlay 投屏', msg)
                break

            if self._stop_event.wait(RESTART_BACKOFF_SECONDS):
                break

        self._cancel_recycle_timer()
        self._terminate_uxplay()


if __name__ == '__main__':
    from macast import cli
    from macast_renderer.mpv import MPVRenderer

    cli(renderer=MPVRenderer(path='mpv'), protocol=AirPlayProtocol())
