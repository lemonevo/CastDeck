# mpv-based live plugin for macast
#
# Macast Metadata
# <macast.title>直播播放器（Live Renderer）</macast.title>
# <macast.renderer>LiveRenderer</macast.renderer>
# <macast.platform>win32,darwin,linux</macast.platform>
# <macast.version>0.3</macast.version>
# <macast.host_version>0.7</macast.host_version>
# <macast.author>lemonevo</macast.author>
# <macast.desc>基于 MPVRenderer 的直播支持，可加载配置目录中的 macast_live.m3u8 观看电视直播。</macast.desc>

import gettext
import logging
import os
import sys

import cherrypy

from macast import MenuItem, Setting, gui
from macast.utils import RENDERER_DIR, SETTING_DIR
from macast_renderer.mpv import MPVRenderer, MPVRendererSetting

logger = logging.getLogger("LiveRenderer")
logger.setLevel(logging.INFO)

RENDERER_PATH = os.path.join(SETTING_DIR, RENDERER_DIR)
LIVE_PATH = os.path.join(RENDERER_PATH, 'macast_live.m3u8')


def parse_m3u8_entries(text):
    """Safely parse #EXTINF entries from a local M3U/M3U8 playlist."""
    entries = []
    if not text:
        return entries
    lines = [line.strip() for line in text.splitlines() if line.strip()]
    idx = 0
    while idx < len(lines):
        line = lines[idx]
        if line.startswith('#EXTINF:'):
            name = line.split(',', 1)[1].strip() if ',' in line else 'Channel'
            if idx + 1 < len(lines) and not lines[idx + 1].startswith('#'):
                entries.append((name or 'Channel', lines[idx + 1]))
                idx += 2
                continue
        idx += 1
    return entries


def load_live_entries(path=LIVE_PATH):
    if not os.path.isfile(path):
        return []
    try:
        with open(path, 'r', encoding='utf-8', errors='replace') as f:
            return parse_m3u8_entries(f.read())
    except OSError as exc:
        logger.warning('Failed to read %s: %s', path, exc)
        return []


def get_lang():
    locale = Setting.get_effective_locale()
    if str(locale).lower().startswith('en'):
        return gettext.gettext
    candidates = [locale]
    if str(locale).lower().startswith('zh') and 'zh_CN' not in candidates:
        candidates.append('zh_CN')
    package_dir = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    roots = [
        os.path.join(sys._MEIPASS, 'i18n')
        if getattr(sys, 'frozen', False) and hasattr(sys, '_MEIPASS') else '',
        os.path.join(package_dir, 'i18n'),
        os.path.join(os.getcwd(), 'i18n'),
    ]
    for root in roots:
        if root and os.path.isdir(root):
            try:
                lang = gettext.translation('macast', localedir=root, languages=candidates)
                return lang.gettext
            except FileNotFoundError:
                continue
    return gettext.gettext


class LiveRenderer(MPVRenderer):
    def __init__(self, path=Setting.mpv_default_path):
        lang = get_lang()
        super(LiveRenderer, self).__init__(lang=lang, path=path)
        self.renderer_setting = LiveRendererSetting(lang)


class LiveRendererSetting(MPVRendererSetting):
    def __init__(self, lang=gettext.gettext):
        super(LiveRendererSetting, self).__init__()
        self._lang = lang
        entries = load_live_entries()
        live_items = []
        if os.path.isfile(LIVE_PATH):
            live_items.append(MenuItem(lang('PlayList'), self.on_start_click, data=LIVE_PATH))
        for title, url in entries:
            live_items.append(MenuItem(title, self.on_start_click, data=url))
        if not live_items:
            live_items.append(MenuItem('请将 macast_live.m3u8 放入 renderer 目录', enabled=False))
        self.liveItem = MenuItem(lang('LiveList'), children=live_items)
        self.lastItem = None

    def build_menu(self):
        live_menu = [MenuItem('Live v0.3', enabled=False), self.liveItem]
        for menu_item in super(LiveRendererSetting, self).build_menu():
            live_menu.append(menu_item)
        return live_menu

    @property
    def renderer(self):
        renderers = cherrypy.engine.publish('get_renderer')
        if len(renderers) == 0:
            logger.error("Unable to find an available renderer.")
            return None
        return renderers.pop()

    @property
    def protocol(self):
        protocols = cherrypy.engine.publish('get_protocol')
        if len(protocols) > 0:
            return protocols.pop()
        return None

    def on_start_click(self, item):
        if self.lastItem and self.lastItem.data == item.data:
            return
        logger.info('Live channel: %s -> %s', item.text, item.data)
        renderer = self.renderer
        if renderer is None:
            return
        renderer.set_media_title(item.text)
        renderer.set_media_url(item.data)
        protocol = self.protocol
        if protocol is not None:
            protocol.set_state_url(item.data)

        if self.lastItem:
            self.lastItem.checked = False
        item.checked = True
        self.lastItem = item


if __name__ == '__main__':
    gui(LiveRenderer())
