# Copyright (c) 2021 by xfangfang. All Rights Reserved.
#
# Using IINA as DLNA media renderer
#
# Macast Metadata
# <macast.title>IINA 播放器（IINA Renderer）</macast.title>
# <macast.renderer>IINARenderer</macast.renderer>
# <macast.platform>darwin</macast.platform>
# <macast.version>0.32</macast.version>
# <macast.host_version>0.7</macast.host_version>
# <macast.author>lemonevo</macast.author>
# <macast.desc>用 IINA 播放。IINA 基于 mpv，体验与内置 MPV 渲染器相近。</macast.desc>

import gettext
import json
import logging
import os
import shutil
import socket
import subprocess
import threading
import time
from queue import Empty, Queue

import cherrypy

from macast import RendererSetting, Setting, gui
from macast_renderer.mpv import MPVRenderer

DEFAULT_IINA_PATHS = (
    '/Applications/IINA.app/Contents/MacOS/iina-cli',
    os.path.expanduser('~/Applications/IINA.app/Contents/MacOS/iina-cli'),
)

logger = logging.getLogger("IINARenderer")
logger.setLevel(logging.INFO)


def find_iina_cli(configured_path=None):
    """Locate iina-cli from user settings, PATH, or standard macOS app folders."""
    candidates = []
    if configured_path:
        candidates.append(os.path.expanduser(str(configured_path).strip()))
    in_path = shutil.which('iina-cli')
    if in_path:
        candidates.append(in_path)
    candidates.extend(DEFAULT_IINA_PATHS)
    for path in candidates:
        if path and os.path.isfile(path) and os.access(path, os.X_OK):
            return path
    return None


class IINARenderer(MPVRenderer):
    def __init__(self):
        super(IINARenderer, self).__init__(gettext.gettext, DEFAULT_IINA_PATHS[0])
        self.renderer_setting = RendererSetting()
        self.command_queue = Queue()
        self.mpv_thread = None
        self.ipc_thread = None
        self.iina = None
        self.is_iina_start = False

    def _clear_command_queue(self):
        while True:
            try:
                self.command_queue.get_nowait()
                self.command_queue.task_done()
            except Empty:
                break

    def _cleanup_socket_file(self):
        if os.name != 'nt' and self.mpv_sock and os.path.exists(self.mpv_sock):
            try:
                os.remove(self.mpv_sock)
            except OSError:
                pass

    def command_send_thread(self):
        logger.info("IINA command thread started")
        while self.running:
            try:
                command = self.command_queue.get(timeout=0.5)
            except Empty:
                continue
            if not self.is_iina_start:
                self.command_queue.task_done()
                continue
            error_time = 10
            sent = False
            while error_time > 0 and self.running and self.is_iina_start:
                error_time -= 1
                msg = json.dumps({"command": command}) + '\n'
                try:
                    if self.ipc_sock is None:
                        raise OSError('IINA IPC socket not connected yet')
                    self.ipc_sock.sendall(msg.encode('utf-8'))
                    sent = True
                    time.sleep(0.05)
                    break
                except Exception as e:
                    logger.debug('IINA sendCommand retry: %s', e)
                    time.sleep(0.5)
            self.command_queue.task_done()
            if not sent and self.is_iina_start:
                cherrypy.engine.publish(
                    "app_notify",
                    "IINA Renderer",
                    "无法与 IINA 通信，请确认 IINA 已正常运行。",
                )
                logger.error("Failed to send command to IINA: %s", command)
                self._clear_command_queue()

    def set_media_stop(self):
        self.is_iina_start = False
        self.ipc_running = False
        self.file_loaded = False
        self._clear_command_queue()

        proc = self.iina
        self.iina = None
        if proc is not None:
            try:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=2.0)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait(timeout=1.0)
            except Exception as e:
                logger.debug('Stop IINA error: %s', e)

        if self.ipc_sock is not None:
            try:
                self.ipc_sock.close()
            except OSError:
                pass
            self.ipc_sock = None

        thread = self.ipc_thread
        if thread is not None and thread.is_alive() and thread is not threading.current_thread():
            thread.join(timeout=2.0)
        self.ipc_thread = None
        self._cleanup_socket_file()
        cherrypy.engine.publish('renderer_av_stop')

    def set_media_url(self, data, start='0'):
        """Load media URL into IINA, starting iina-cli if needed."""

        def position_to_second(position: str) -> int:
            pos = str(position).split(':')
            if len(pos) < 3:
                return 0
            try:
                return int(pos[0]) * 3600 + int(pos[1]) * 60 + int(pos[2])
            except ValueError:
                return 0

        try:
            start_sec = int(float(start))
        except (TypeError, ValueError):
            start_sec = position_to_second(start)

        self.file_loaded = False
        if not self.is_iina_start or (self.iina is not None and self.iina.poll() is not None):
            self.set_media_stop()
            if not self.start_iina(data, start_sec):
                self.set_state_stop()
                return
            self.ipc_thread = threading.Thread(
                target=self.start_ipc,
                daemon=True,
                name="IINA_IPC_THREAD",
            )
            self.ipc_thread.start()
        else:
            self.send_command(['loadfile', data, 'replace', '-1', f'start={start_sec}'])
        cherrypy.engine.publish('renderer_av_uri', data)

    def send_command(self, command):
        """Queue a JSON IPC command for IINA."""
        if self.is_iina_start:
            self.command_queue.put(command)
            return True
        return False

    def set_observe(self):
        super(IINARenderer, self).set_observe()
        self.set_media_volume(100)

    def start_iina(self, url, start=0):
        """Start iina-cli for the requested media URL."""
        configured = Setting.setting.get('IINA_Path') if isinstance(Setting.setting, dict) else None
        binary = find_iina_cli(configured)
        if not binary:
            msg = '未找到 IINA（iina-cli），请先安装 IINA.app 或在设置中指定 IINA_Path。'
            logger.error(msg)
            cherrypy.engine.publish('app_notify', 'IINA Renderer', msg)
            return False

        self.path = binary
        self._cleanup_socket_file()
        params = [
            self.path,
            '--no-stdin',
            '--keep-running',
            f'--mpv-input-ipc-server={self.mpv_sock}',
        ]
        if start > 0:
            params.append(f'--mpv-start={start}')
        params.append(url)
        logger.info("Starting IINA: %s", self.path)
        cherrypy.engine.publish('mpv_start')
        try:
            self.iina = subprocess.Popen(
                params,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
                stdin=subprocess.DEVNULL,
                env=Setting.get_system_env(),
            )
        except OSError as exc:
            logger.error("Failed to launch IINA: %s", exc)
            cherrypy.engine.publish('app_notify', 'IINA Renderer', f'无法启动 IINA：{exc}')
            self.iina = None
            self.is_iina_start = False
            return False

        self.is_iina_start = True
        return True

    def start_ipc(self):
        """Connect to IINA's mpv IPC socket and forward playback state updates."""
        if self.ipc_running:
            logger.debug("IINA IPC is already running")
            return
        self.ipc_running = True
        error_time = 0
        interval = 0.5
        while self.ipc_running and self.running and self.is_iina_start:
            try:
                time.sleep(interval)
                sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
                sock.connect(self.mpv_sock)
                self.ipc_sock = sock
                cherrypy.engine.publish('mpvipc_start')
                cherrypy.engine.publish('renderer_start')
                self.ipc_once_connected = True
                interval = 0.5
                self.set_observe()
            except Exception as e:
                error_time += 1
                if error_time > 20:
                    interval = 2
                if self.iina is not None and self.iina.poll() is not None:
                    self.is_iina_start = False
                    self.ipc_running = False
                    self.set_state_stop()
                    break
                logger.debug("IINA IPC reconnecting: %s", e)
                continue

            res = b''
            while self.ipc_running and self.is_iina_start:
                try:
                    data = self.ipc_sock.recv(1048576)
                    if data == b'':
                        break
                    res += data
                    if data[-1] != 10:
                        continue
                except Exception as e:
                    logger.debug(e)
                    break
                try:
                    msgs = res.decode('utf-8', errors='replace').strip().split('\n')
                    for msg in msgs:
                        if msg:
                            self.update_state(msg)
                except Exception as e:
                    logger.error("IINA IPC decode error: %s", e)
                finally:
                    res = b''

            if self.ipc_sock is not None:
                try:
                    self.ipc_sock.close()
                except OSError:
                    pass
                self.ipc_sock = None
            logger.info("IINA IPC stopped")

    def start(self):
        super(MPVRenderer, self).start()
        logger.info("Starting IINARenderer")
        self.mpv_thread = threading.Thread(
            target=self.command_send_thread,
            daemon=True,
            name="IINA_COMMAND_SEND",
        )
        self.mpv_thread.start()

    def stop(self):
        super(MPVRenderer, self).stop()
        logger.info("Stopping IINARenderer")
        self.set_media_stop()


if __name__ == '__main__':
    Setting.load()
    gui(IINARenderer())
