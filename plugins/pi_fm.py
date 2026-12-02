# Copyright (c) 2021 by xfangfang. All Rights Reserved.
#
# Using pi_fm_rds as DLNA media renderer
# https://github.com/ChristopheJacquet/PiFmRds
#
# Macast Metadata
# <macast.title>树莓派 FM 发射（PIFMRDS Renderer）</macast.title>
# <macast.renderer>PIFMRenderer</macast.renderer>
# <macast.platform>linux</macast.platform>
# <macast.version>0.2</macast.version>
# <macast.host_version>0.7</macast.host_version>
# <macast.author>lemonevo</macast.author>
# <macast.desc>树莓派 FM（PIFMRDS）发射支持，仅适用于树莓派，详情见插件仓库。</macast.desc>

import time
import threading
import subprocess
from macast import cli
from macast.renderer import Renderer


class PIFMRenderer(Renderer):
    def __init__(self):
        super(PIFMRenderer, self).__init__()
        self.start_position = 0
        self.position_thread_running = True
        self.position_thread = threading.Thread(target=self.position_tick, daemon=True)
        self.position_thread.start()
        self.sox = None
        self.fm = None

    def position_tick(self):
        while self.position_thread_running:
            time.sleep(1)
            self.start_position += 1
            sec = self.start_position
            position = '%d:%02d:%02d' % (sec // 3600, (sec % 3600) // 60, sec % 60)
            self.set_state_position(position)

    def _ensure_fm(self):
        if self.fm is None or self.fm.poll() is not None:
            self.fm = subprocess.Popen(
                ['sudo', 'pi_fm_rds', '-freq', '108', '-audio', '-'],
                stdin=subprocess.PIPE,
                bufsize=1024,
            )

    def set_media_stop(self):
        if self.sox is not None:
            try:
                self.sox.terminate()
                self.sox.wait(timeout=2.0)
            except Exception:
                pass
            self.sox = None
        self.set_state_transport('STOPPED')

    def set_media_url(self, data, start=0):
        self.set_media_stop()
        self.start_position = 0
        self._ensure_fm()
        self.sox = subprocess.Popen(
            ['sox', '-t', 'mp3', data, '-t', 'wav', '-'],
            stdout=self.fm.stdin,
        )
        self.set_state_transport("PLAYING")

    def stop(self):
        super(PIFMRenderer, self).stop()
        self.position_thread_running = False
        self.set_media_stop()
        if self.fm is not None:
            try:
                self.fm.terminate()
                self.fm.wait(timeout=2.0)
            except Exception:
                pass
            self.fm = None


if __name__ == '__main__':
    cli(PIFMRenderer())
