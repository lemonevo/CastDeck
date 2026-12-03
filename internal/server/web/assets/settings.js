"use strict";

const REPO_URL = ["https", "://github.com/lemonevo/CastDeck"].join("");

const I18N = {
    zh: {
        subtitle: "跨平台原生 Go 投屏接收端 · DLNA / AirPlay / B 站弹幕",
        langAuto: "自动",
        localService: "本地服务",
        connecting: "正在连接",
        connectFailed: "连接失败",
        tabOverview: "概览与组件",
        tabSettings: "设置",
        tabLogs: "运行日志",
        tabHelp: "使用说明",
        f1Tag: "原生多协议",
        f1Title: "DLNA · AirPlay · B 站",
        f1Desc: "全部协议与播放器已内置于单一原生二进制中，可直接切换主协议或开启并行接收。",
        f2Tag: "播放增强",
        f2Title: "MPV / IINA & RTX",
        f2Desc: "macOS 支持 MPV 与 IINA；Windows 支持 RTX Video 超分/HDR 与 PotPlayer。",
        f3Tag: "本地安全",
        f3Title: "回环管理 · 局域网遥控",
        f3Desc: "控制台仅限本机访问并校验会话令牌；手机可通过 6 位 PIN 码安全使用 /remote。",
        componentsTitle: "核心与已安装插件",
        componentsDesc: "核心仅内置 MPV 与 DLNA，已下载的远程插件显示实际磁盘占用，卸载即删除本地文件",
        storeTitle: "远程插件商店（GitHub Releases）",
        storeDesc: "按需从远程仓库下载独立 Go 插件二进制并校验 SHA256，节约存储空间",
        loadingStore: "正在从远程仓库拉取插件清单……",
        storeFailed: "无法拉取远程插件清单：{error}",
        allPluginsInstalled: "当前系统可用的远程插件已全部安装。",
        installPlugin: "下载安装",
        installingPlugin: "正在下载……",
        notAvailableForOS: "暂不支持当前系统架构",
        removePlugin: "卸载删除",
        removingPlugin: "正在删除……",
        refresh: "刷新",
        localOnly: "仅限本机",
        settingsTitle: "系统与投屏设置",
        settingsDesc: "修改后点击「保存并生效」，支持热重载的参数会立即应用。",
        basicSettingsTitle: "基础与播放器",
        fieldFriendlyName: "设备显示名称",
        fieldPort: "服务端口（0 为自动，修改需重启）",
        fieldVolume: "默认音量（0–100）",
        fieldPlayerHW: "硬件解码",
        fieldPlayerOntop: "播放器窗口置顶",
        fieldStartAtLogin: "开机自启",
        networkRemoteTitle: "局域网遥控（/remote）与网卡过滤",
        fieldRemoteEnabled: "启用局域网网页遥控",
        fieldRemotePin: "6 位配对码（留空自动生成）",
        fieldRemoteUrls: "手机访问地址",
        remoteDisabledHint: "勾选上方开关并保存后生效",
        interfacesTitle: "屏蔽虚拟网卡 / VPN 接口",
        interfacesHint: "勾选需要屏蔽的接口（如 utun / docker），避免手机搜不到设备。",
        loadingInterfaces: "正在扫描本机网卡……",
        noInterfaces: "未检测到非回环 IPv4 网卡。",
        interfaceOffline: "当前未在线",
        airplaySettingsTitle: "AirPlay 进阶参数（可选，仅在使用 UxPlay 时需要）",
        fieldAirplayName: "AirPlay 名称（留空则复用设备名）",
        fieldAirplayFps: "镜像帧率上限（默认 60）",
        fieldAirplayRes: "自定义分辨率（如 1920x1080@60）",
        fieldAirplaySink: "视频渲染输出（如 osxvideosink）",
        fieldAirplayPath: "自定义 uxplay 路径（留空自动查找）",
        protocolOn: "已启用",
        protocolEnable: "开启",
        protocolDisable: "关闭",
        expertJson: "专家模式：直接编辑 castdeck_setting.json",
        formatJson: "格式化",
        reloadSettings: "重新读取",
        saveReload: "保存并生效",
        logsTitle: "运行日志",
        logsDesc: "实时查看 CastDeck 引擎运行状态与错误排查信息",
        copy: "复制",
        copied: "已复制",
        copyFailed: "复制失败",
        loadingLogs: "正在读取日志……",
        noLogs: "暂无日志。",
        helpTitle: "使用说明",
        helpDesc: "三步完成局域网投屏，按需开启弹幕、AirPlay 与网页遥控",
        helpStep1Title: "连接同一局域网",
        helpStep1Prefix: "手机、平板与电脑处于同一 Wi-Fi，并放行防火墙 ",
        helpStep1Suffix: "。",
        helpStep2Title: "选择设备投屏",
        helpStep2Prefix: "在视频 App 点击投屏，选择名称含 ",
        helpStep2Suffix: " 的设备即可播放。",
        helpStep3Title: "按需扩展功能",
        helpStep3Desc: "在「概览与组件」或顶部菜单栏开启 B 站弹幕、AirPlay 或切换播放器。",
        helpTip1Title: "搜不到设备怎么办？",
        helpTip1Prefix: "开启 VPN 或虚拟机时，可在「设置」屏蔽 ",
        helpTip1Suffix: " 等虚拟网卡。",
        helpTip2Title: "手机网页遥控",
        helpTip2Prefix: "在「设置」启用 ",
        helpTip2Suffix: " 并设置 6 位配对码，手机浏览器打开局域网地址即可控制。",
        hdrTitle: "Windows RTX Video 超分 / HDR 说明",
        hdrDesc: "受支持的 NVIDIA RTX 显卡会自动配置 VSR 与 HDR（可在托盘菜单分别开关）。开启 HDR 需支持 HDR 的显示器、较新驱动，并在 Windows「设置 → 系统 → 显示 → HDR」中启用。",
        helpFooterPrefix: "源码、构建指南与许可证说明见 ",
        githubRepo: "GitHub 仓库",
        helpFooterSuffix: "。",
        loadingComponents: "正在读取本地组件……",
        localComponent: "本地内置组件",
        noExtraComponents: "未发现可用组件。",
        activeNow: "当前启用",
        activate: "设为启用",
        activating: "正在切换……",
        readFailed: "读取失败：{error}",
        reading: "正在读取……",
        settingsLoaded: "已读取最新配置",
        jsonFormatted: "已格式化 JSON",
        jsonMustBeObject: "必须是 JSON 对象",
        jsonFormatError: "JSON 格式错误：{error}",
        saving: "正在保存……",
        saveFailed: "保存失败",
        savedReloading: "已保存并热重载生效",
        saveInterrupted: "保存失败：{error}",
        actionFailed: "操作失败",
    },
    en: {
        subtitle: "Native Go Media Receiver · DLNA / AirPlay / Bilibili Danmaku",
        langAuto: "Auto",
        localService: "Local Service",
        connecting: "Connecting",
        connectFailed: "Disconnected",
        tabOverview: "Overview",
        tabSettings: "Settings",
        tabLogs: "Logs",
        tabHelp: "Help",
        f1Tag: "Multi-Protocol",
        f1Title: "DLNA · AirPlay · Bilibili",
        f1Desc: "All protocols and renderers are built into a single native binary—switch or run in parallel anytime.",
        f2Tag: "Playback",
        f2Title: "MPV / IINA & RTX",
        f2Desc: "macOS supports MPV and IINA; Windows supports RTX Video VSR/HDR and PotPlayer.",
        f3Tag: "Local Security",
        f3Title: "Localhost Only · PIN Remote",
        f3Desc: "Settings are restricted to localhost with CSRF tokens; phones can use /remote with a 6-digit PIN.",
        componentsTitle: "Core & Installed Plugins",
        componentsDesc: "Core bundles MPV & DLNA only; downloaded plugins show disk size and uninstalling deletes files",
        storeTitle: "Remote Plugin Store (GitHub Releases)",
        storeDesc: "Download standalone Go plugin binaries on demand with SHA256 verification to save disk space",
        loadingStore: "Fetching remote plugin catalog...",
        storeFailed: "Failed to load remote plugin catalog: {error}",
        allPluginsInstalled: "All remote plugins for this platform are already installed.",
        installPlugin: "Download",
        installingPlugin: "Downloading...",
        notAvailableForOS: "Not built for this OS/arch",
        removePlugin: "Uninstall",
        removingPlugin: "Removing...",
        refresh: "Refresh",
        localOnly: "Local Only",
        settingsTitle: "Settings",
        settingsDesc: "Click Save & Apply to persist changes and hot-reload active services.",
        basicSettingsTitle: "General & Player",
        fieldFriendlyName: "Device Display Name",
        fieldPort: "Service Port (0 = auto, restart required)",
        fieldVolume: "Default Volume (0–100)",
        fieldPlayerHW: "Hardware Decoding",
        fieldPlayerOntop: "Always on Top",
        fieldStartAtLogin: "Start at Login",
        networkRemoteTitle: "LAN Web Remote (/remote) & Interface Filter",
        fieldRemoteEnabled: "Enable LAN Web Remote",
        fieldRemotePin: "6-digit PIN (auto-generated if empty)",
        fieldRemoteUrls: "Mobile Access URLs",
        remoteDisabledHint: "Enable and save to activate",
        interfacesTitle: "Block Virtual / VPN Network Interfaces",
        interfacesHint: "Check virtual or VPN interfaces (such as utun / docker) to exclude them from SSDP discovery.",
        loadingInterfaces: "Scanning network interfaces...",
        noInterfaces: "No non-loopback IPv4 interfaces detected.",
        interfaceOffline: "Offline",
        airplaySettingsTitle: "AirPlay Options (Optional, for UxPlay)",
        fieldAirplayName: "AirPlay Name (defaults to device name)",
        fieldAirplayFps: "Max Mirroring FPS (default 60)",
        fieldAirplayRes: "Custom Resolution (e.g. 1920x1080@60)",
        fieldAirplaySink: "Video Sink (e.g. osxvideosink)",
        fieldAirplayPath: "Custom uxplay Path (auto-detected if empty)",
        protocolOn: "Enabled",
        protocolEnable: "Enable",
        protocolDisable: "Disable",
        expertJson: "Expert Mode: Edit castdeck_setting.json directly",
        formatJson: "Format",
        reloadSettings: "Reload",
        saveReload: "Save & Apply",
        logsTitle: "Runtime Logs",
        logsDesc: "Inspect live CastDeck engine output and diagnostics",
        copy: "Copy",
        copied: "Copied",
        copyFailed: "Copy failed",
        loadingLogs: "Loading logs...",
        noLogs: "No logs available.",
        helpTitle: "Quick Start",
        helpDesc: "Cast over LAN in 3 steps, with optional danmaku, AirPlay, and web remote",
        helpStep1Title: "Join the Same LAN",
        helpStep1Prefix: "Connect phone and computer to the same Wi-Fi and allow ",
        helpStep1Suffix: " through the firewall.",
        helpStep2Title: "Cast to CastDeck",
        helpStep2Prefix: "Tap Cast in your video app and pick the device named ",
        helpStep2Suffix: ".",
        helpStep3Title: "Enable Extensions",
        helpStep3Desc: "Turn on Bilibili danmaku, AirPlay, or switch players in Overview or the menu bar.",
        helpTip1Title: "Device Not Found?",
        helpTip1Prefix: "If using a VPN or VM, block virtual interfaces like ",
        helpTip1Suffix: " in Settings.",
        helpTip2Title: "Mobile Web Remote",
        helpTip2Prefix: "Enable ",
        helpTip2Suffix: " with a 6-digit PIN in Settings, then open the LAN URL on your phone.",
        hdrTitle: "Windows RTX Video VSR & HDR Notes",
        hdrDesc: "Supported NVIDIA RTX GPUs configure VSR and HDR automatically (toggleable in the tray menu). HDR requires an HDR display, recent drivers, and Windows HDR enabled under System -> Display -> HDR.",
        helpFooterPrefix: "Source code, build guides, and licenses are available in the ",
        githubRepo: "GitHub repository",
        helpFooterSuffix: ".",
        loadingComponents: "Loading local components...",
        localComponent: "Built-in component",
        noExtraComponents: "No components available.",
        activeNow: "Active",
        activate: "Activate",
        activating: "Switching...",
        readFailed: "Failed to load: {error}",
        reading: "Loading...",
        settingsLoaded: "Latest settings loaded",
        jsonFormatted: "JSON formatted",
        jsonMustBeObject: "Must be a JSON object",
        jsonFormatError: "Invalid JSON: {error}",
        saving: "Saving...",
        saveFailed: "Save failed",
        savedReloading: "Saved and applied",
        saveInterrupted: "Save failed: {error}",
        actionFailed: "Action failed",
    },
};

const state = {
    csrfToken: "",
    languagePref: "auto",
    serverLocale: "",
    platform: "",
    uiLang: "zh",
    versionText: "",
    activeRenderer: "",
    activeProtocol: "",
    extraProtocols: [],
    enabledProtocols: [],
    remoteEnabled: false,
    remotePin: "",
    remoteUrls: [],
    components: [],
    storePlugins: [],
    storeError: "",
    interfaces: [],
};

const resolveUiLang = (pref, locale) => {
    if (pref === "zh_CN") {
        return "zh";
    }
    if (pref === "en_US") {
        return "en";
    }
    const serverLocale = locale && locale !== "auto" ? locale : "";
    const candidate = String(serverLocale || navigator.language || "zh").toLowerCase();
    return candidate.startsWith("zh") ? "zh" : "en";
};

const t = (key, vars = {}) => {
    const dict = I18N[state.uiLang] || I18N.en;
    const template = dict[key] || I18N.en[key] || key;
    return template.replace(/\{(\w+)\}/g, (_, name) => (
        vars[name] !== undefined ? String(vars[name]) : ""
    ));
};

const isComponentActive = (type, title, idName) => {
    if (type === "protocol") {
        return title === state.activeProtocol || idName === state.activeProtocol;
    }
    return title === state.activeRenderer || idName === state.activeRenderer;
};

const supportsCurrentPlatform = (platformSpec) => {
    if (!platformSpec || !state.platform) {
        return true;
    }
    return platformSpec.split(",").map((p) => p.trim()).includes(state.platform);
};

const applyTranslations = () => {
    state.uiLang = resolveUiLang(state.languagePref, state.serverLocale);
    document.documentElement.lang = state.uiLang === "zh" ? "zh-CN" : "en";
    document.querySelectorAll("[data-i18n]").forEach((el) => {
        const key = el.dataset.i18n;
        if (key === "connecting" && state.versionText) {
            return;
        }
        el.textContent = t(key);
    });
    document.querySelectorAll("[data-lang]").forEach((btn) => {
        btn.classList.toggle("active", btn.dataset.lang === state.languagePref);
    });
    const helpFooter = document.querySelector(".help-footer");
    const repoAnchor = helpFooter ? helpFooter.querySelector("a") : null;
    if (helpFooter && repoAnchor) {
        repoAnchor.href = REPO_URL;
        repoAnchor.textContent = t("githubRepo");
        helpFooter.replaceChildren(
            document.createTextNode(t("helpFooterPrefix")),
            repoAnchor,
            document.createTextNode(t("helpFooterSuffix")),
        );
    }
    if (state.components.length > 0) {
        renderComponents();
    }
};

const api = async (query, params = {}) => {
    const search = new URLSearchParams({ query, ...params });
    const response = await fetch(`/api?${search}`, {
        cache: "no-store",
        credentials: "same-origin",
    });
    if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
    }
    return response.json();
};

const setMessage = (element, message, isError = false) => {
    if (!element) {
        return;
    }
    element.textContent = message;
    element.classList.toggle("error", isError);
};

const setConnectionStatus = (text, isError = false) => {
    const version = document.querySelector("#version");
    const pill = document.querySelector("#status-pill");
    state.versionText = text;
    if (version) {
        version.textContent = text;
    }
    if (pill) {
        pill.classList.toggle("is-error", isError);
    }
};

const normalizePage = (raw) => {
    const s = String(raw || "1");
    if (s === "5") {
        return "4";
    }
    return ["1", "2", "3", "4"].includes(s) ? s : "1";
};

const showPage = (page) => {
    const normalized = normalizePage(page);
    document.querySelectorAll("[data-panel]").forEach((panel) => {
        panel.hidden = panel.dataset.panel !== normalized;
    });
    document.querySelectorAll("[data-page]").forEach((button) => {
        const active = button.dataset.page === normalized;
        button.classList.toggle("active", active);
        button.setAttribute("aria-selected", active ? "true" : "false");
    });
    const url = new URL(window.location.href);
    url.searchParams.set("page", normalized);
    window.history.replaceState({ page: normalized }, "", url);
    return normalized;
};

const activatePage = (page) => {
    const active = showPage(page);
    if (active === "2") {
        loadSettings();
    } else if (active === "3") {
        loadLog();
    }
};

const loadSession = async () => {
    const session = await api("session");
    state.csrfToken = session.csrf_token;
};

const renderEmpty = (target, text) => {
    if (!target) {
        return;
    }
    const empty = document.createElement("div");
    empty.className = "empty-state";
    empty.textContent = text;
    target.replaceChildren(empty);
};

const activateComponent = async (pluginType, title, button) => {
    if (button) {
        button.disabled = true;
        button.textContent = t("activating");
    }
    try {
        const body = new URLSearchParams({
            "activate-plugin": JSON.stringify({ type: pluginType, title }),
        });
        const response = await fetch("/", {
            method: "POST",
            credentials: "same-origin",
            headers: {
                "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
                "X-Macast-CSRF": state.csrfToken,
            },
            body,
        });
        if (!response.ok) {
            throw new Error(`HTTP ${response.status}`);
        }
        const result = await response.json();
        if (result.code !== 0) {
            throw new Error(result.message || t("actionFailed"));
        }
        if (pluginType === "protocol") {
            state.activeProtocol = title;
        } else {
            state.activeRenderer = title;
        }
        await loadComponents();
    } catch (error) {
        if (button) {
            button.disabled = false;
            button.textContent = t("activate");
        }
    }
};

const formatBytes = (bytes) => {
    if (!bytes || bytes <= 0) {
        return "";
    }
    if (bytes < 1024 * 1024) {
        return `${(bytes / 1024).toFixed(0)} KB`;
    }
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
};

const installPlugin = async (id, title, button) => {
    if (button) {
        button.disabled = true;
        button.textContent = t("installingPlugin");
    }
    try {
        const body = new URLSearchParams({
            "install-plugin": JSON.stringify({ id, title }),
        });
        const response = await fetch("/", {
            method: "POST",
            credentials: "same-origin",
            headers: {
                "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
                "X-Macast-CSRF": state.csrfToken,
            },
            body,
        });
        if (!response.ok) {
            throw new Error(`HTTP ${response.status}`);
        }
        const result = await response.json();
        if (result.code !== 0) {
            throw new Error(result.message || t("actionFailed"));
        }
        await Promise.all([loadComponents(), loadStore()]);
    } catch (error) {
        if (button) {
            button.disabled = false;
            button.textContent = t("installPlugin");
            button.title = error.message;
        }
        window.alert(`${t("actionFailed")}: ${error.message}`);
    }
};

const removePlugin = async (id, title, button) => {
    if (button) {
        button.disabled = true;
        button.textContent = t("removingPlugin");
    }
    try {
        const body = new URLSearchParams({
            "remove-plugin": JSON.stringify({ id, title }),
        });
        const response = await fetch("/", {
            method: "POST",
            credentials: "same-origin",
            headers: {
                "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
                "X-Macast-CSRF": state.csrfToken,
            },
            body,
        });
        if (response.ok) {
            const result = await response.json();
            if (result.code === 0) {
                await Promise.all([loadComponents(), loadStore()]);
                return;
            }
        }
    } catch (error) {
        // ignore
    }
    await Promise.all([loadComponents(), loadStore()]);
};

const isProtocolEnabled = (title, idName) => state.enabledProtocols.some((p) => p === title || p === idName);

const buildComponentCard = (component, installed) => {
    const titleText = component.title || component.renderer || component.protocol || "Component";
    const idName = component.id || component.renderer || component.protocol || titleText;
    const type = component.type === "protocol" ? "protocol" : "renderer";
    const isProto = type === "protocol";
    const protoEnabled = installed && isProto && isProtocolEnabled(titleText, idName);
    const active = installed && (isProto ? protoEnabled : isComponentActive(type, titleText, idName));

    const card = document.createElement("article");
    card.className = `component-card${active ? " is-active" : ""}`;

    const head = document.createElement("div");
    head.className = "card-head";
    const title = document.createElement("strong");
    title.textContent = titleText;
    const badges = document.createElement("div");
    badges.className = "card-badges";
    if (protoEnabled) {
        const pPill = document.createElement("span");
        pPill.className = "active-pill";
        pPill.textContent = t("protocolOn");
        badges.append(pPill);
    }
    const badge = document.createElement("span");
    badge.className = "type-pill";
    badge.textContent = isProto ? "Protocol" : "Renderer";
    badges.append(badge);
    head.append(title, badges);

    const description = document.createElement("p");
    const descText = (state.uiLang === "en" && component.desc_en) ? component.desc_en : (component.desc || t("localComponent"));
    description.textContent = descText;

    const footer = document.createElement("div");
    footer.className = "component-actions";
    const sizeLabel = formatBytes(installed ? component.size_bytes : component.asset_size);
    const meta = document.createElement("small");
    meta.textContent = [
        component.version ? `v${component.version}` : "",
        sizeLabel,
        component.author || "CastDeck",
    ].filter(Boolean).join(" · ");

    const actionsBox = document.createElement("div");
    actionsBox.className = "plugin-buttons";
    if (!installed) {
        const installBtn = document.createElement("button");
        installBtn.type = "button";
        installBtn.className = "secondary";
        if (component.available === false) {
            installBtn.disabled = true;
            installBtn.textContent = t("notAvailableForOS");
        } else {
            installBtn.textContent = t("installPlugin");
            installBtn.addEventListener("click", () => installPlugin(idName, titleText, installBtn));
        }
        actionsBox.append(installBtn);
    } else if (isProto) {
        const toggleBtn = document.createElement("button");
        toggleBtn.type = "button";
        toggleBtn.className = protoEnabled ? "ghost" : "secondary";
        toggleBtn.textContent = protoEnabled ? t("protocolDisable") : t("protocolEnable");
        if (protoEnabled && state.enabledProtocols.length <= 1) {
            toggleBtn.disabled = true;
        } else {
            toggleBtn.addEventListener("click", () => toggleProtocol(titleText, !protoEnabled, toggleBtn));
        }
        actionsBox.append(toggleBtn);
        if (!component.builtin) {
            const rmBtn = document.createElement("button");
            rmBtn.type = "button";
            rmBtn.className = "ghost";
            rmBtn.textContent = t("removePlugin");
            rmBtn.addEventListener("click", () => removePlugin(idName, titleText, rmBtn));
            actionsBox.append(rmBtn);
        }
    } else {
        if (active) {
            const activePill = document.createElement("span");
            activePill.className = "active-pill";
            activePill.textContent = t("activeNow");
            actionsBox.append(activePill);
        } else {
            const btn = document.createElement("button");
            btn.type = "button";
            btn.className = "secondary";
            btn.textContent = t("activate");
            btn.addEventListener("click", () => activateComponent(type, titleText, btn));
            actionsBox.append(btn);
        }
        if (!component.builtin) {
            const rmBtn = document.createElement("button");
            rmBtn.type = "button";
            rmBtn.className = "ghost";
            rmBtn.textContent = t("removePlugin");
            rmBtn.addEventListener("click", () => removePlugin(idName, titleText, rmBtn));
            actionsBox.append(rmBtn);
        }
    }
    footer.append(meta, actionsBox);
    card.append(head, description, footer);
    return card;
};

const renderStore = () => {
    const storeTarget = document.querySelector("#available-plugins");
    if (!storeTarget) {
        return;
    }
    storeTarget.replaceChildren();
    if (state.storeError) {
        renderEmpty(storeTarget, t("storeFailed", { error: state.storeError }));
        return;
    }
    const availableList = state.storePlugins.filter(
        (c) => !c.installed && supportsCurrentPlatform(c.platform),
    );
    if (availableList.length === 0) {
        renderEmpty(storeTarget, t("allPluginsInstalled"));
        return;
    }
    availableList.forEach((c) => storeTarget.append(buildComponentCard(c, false)));
};

const renderComponents = () => {
    const installedTarget = document.querySelector("#components");
    if (!installedTarget) {
        return;
    }
    installedTarget.replaceChildren();
    const installedList = state.components.filter((c) => supportsCurrentPlatform(c.platform));
    if (installedList.length === 0) {
        renderEmpty(installedTarget, t("noExtraComponents"));
    } else {
        installedList.forEach((c) => installedTarget.append(buildComponentCard(c, true)));
    }
    renderStore();
};

const toggleProtocol = async (title, enabled, button) => {
    if (button) {
        button.disabled = true;
    }
    try {
        const body = new URLSearchParams({
            "toggle-protocol": JSON.stringify({ title, enabled }),
        });
        const response = await fetch("/", {
            method: "POST",
            credentials: "same-origin",
            headers: {
                "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
                "X-Macast-CSRF": state.csrfToken,
            },
            body,
        });
        if (response.ok) {
            const result = await response.json();
            if (result.code === 0 && Array.isArray(result.enabled_protocols)) {
                state.enabledProtocols = result.enabled_protocols;
                state.activeProtocol = result.active_protocol || state.activeProtocol;
                state.extraProtocols = Array.isArray(result.extra_protocols) ? result.extra_protocols : [];
                renderComponents();
                return;
            }
        }
    } catch (error) {
        // ignore
    }
    await loadComponents();
};

const loadStore = async () => {
    const storeTarget = document.querySelector("#available-plugins");
    if (storeTarget) {
        renderEmpty(storeTarget, t("loadingStore"));
    }
    state.storeError = "";
    try {
        const data = await api("plugin-repo");
        if (data.code !== 0) {
            state.storeError = data.message || t("actionFailed");
            state.storePlugins = [];
        } else {
            state.storePlugins = Array.isArray(data.plugins) ? data.plugins : [];
        }
    } catch (error) {
        state.storeError = error.message;
        state.storePlugins = [];
    }
    renderStore();
};

const loadComponents = async () => {
    const target = document.querySelector("#components");
    renderEmpty(target, t("loadingComponents"));
    try {
        const data = await api("plugin-info");
        if (data.language) {
            state.languagePref = data.language;
        }
        state.serverLocale = data.locale || "";
        state.platform = data.platform || "";
        state.activeRenderer = data.active_renderer || "";
        state.activeProtocol = data.active_protocol || "";
        state.extraProtocols = Array.isArray(data.extra_protocols) ? data.extra_protocols : [];
        state.enabledProtocols = Array.isArray(data.enabled_protocols)
            ? data.enabled_protocols
            : [state.activeProtocol, ...state.extraProtocols].filter(Boolean);
        state.remoteEnabled = Boolean(data.remote_enabled);
        state.remotePin = data.remote_pin || "";
        state.remoteUrls = Array.isArray(data.remote_urls) ? data.remote_urls : [];
        state.components = Array.isArray(data.plugins) ? data.plugins : [];
        applyTranslations();
        setConnectionStatus(`v${data.version} · ${data.platform}`, false);
        renderComponents();
    } catch (error) {
        setConnectionStatus(`${t("connectFailed")} · ${error.message}`, true);
        renderEmpty(target, t("readFailed", { error: error.message }));
    }
};

const switchLanguage = async (lang) => {
    if (!["auto", "zh_CN", "en_US"].includes(lang) || lang === state.languagePref) {
        return;
    }
    state.languagePref = lang;
    applyTranslations();

    const buttons = document.querySelectorAll("[data-lang]");
    buttons.forEach((btn) => { btn.disabled = true; });
    try {
        const body = new URLSearchParams({ "set-language": lang });
        const response = await fetch("/", {
            method: "POST",
            credentials: "same-origin",
            headers: {
                "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
                "X-Macast-CSRF": state.csrfToken,
            },
            body,
        });
        if (response.ok) {
            const result = await response.json();
            if (result.locale) {
                state.serverLocale = result.locale;
                applyTranslations();
            }
        }
    } finally {
        buttons.forEach((btn) => { btn.disabled = false; });
    }
};

const readJsonSafely = () => {
    const textarea = document.querySelector("#settings-json");
    if (!textarea || !textarea.value.trim()) {
        return {};
    }
    try {
        const parsed = JSON.parse(textarea.value);
        return parsed && !Array.isArray(parsed) && typeof parsed === "object" ? parsed : {};
    } catch (error) {
        return null;
    }
};

const renderInterfaces = (interfaces, blockedSet) => {
    const container = document.querySelector("#interface-list");
    if (!container) {
        return;
    }
    container.replaceChildren();
    const seen = new Set();
    const items = [];
    interfaces.forEach((iface) => {
        seen.add(iface.name);
        items.push({
            name: iface.name,
            addresses: Array.isArray(iface.addresses) ? iface.addresses : [],
            blocked: blockedSet.has(iface.name),
        });
    });
    blockedSet.forEach((name) => {
        if (!seen.has(name)) {
            items.push({ name, addresses: [], blocked: true });
        }
    });

    if (items.length === 0) {
        renderEmpty(container, t("noInterfaces"));
        return;
    }

    items.forEach((item) => {
        const label = document.createElement("label");
        label.className = "iface-item";
        const checkbox = document.createElement("input");
        checkbox.type = "checkbox";
        checkbox.value = item.name;
        checkbox.checked = item.blocked;
        checkbox.addEventListener("change", syncFormToJson);

        const meta = document.createElement("span");
        meta.className = "iface-meta";
        const nameEl = document.createElement("strong");
        nameEl.textContent = item.name;
        const addrEl = document.createElement("small");
        addrEl.textContent = item.addresses.length > 0
            ? item.addresses.join(", ")
            : t("interfaceOffline");
        meta.append(nameEl, addrEl);

        label.append(checkbox, meta);
        container.append(label);
    });
};

const renderRemoteUrls = (enabled) => {
    const target = document.querySelector("#remote-url-list");
    if (!target) {
        return;
    }
    target.replaceChildren();
    if (!enabled || state.remoteUrls.length === 0) {
        const hint = document.createElement("span");
        hint.className = "field-hint";
        hint.textContent = t("remoteDisabledHint");
        target.append(hint);
        return;
    }
    state.remoteUrls.forEach((url) => {
        const code = document.createElement("code");
        code.textContent = url;
        target.append(code);
    });
};

const populateSettingsForm = (settings) => {
    const setVal = (selector, value) => {
        const el = document.querySelector(selector);
        if (el) {
            el.value = value === undefined || value === null ? "" : String(value);
        }
    };
    const setCheck = (selector, checked) => {
        const el = document.querySelector(selector);
        if (el) {
            el.checked = Boolean(checked);
        }
    };
    setVal("#cfg-friendly-name", settings.DLNA_FriendlyName || "");
    setVal("#cfg-port", settings.ApplicationPort !== undefined ? settings.ApplicationPort : 0);
    setVal("#cfg-volume", settings.PlayerDefaultVolume !== undefined ? settings.PlayerDefaultVolume : 80);
    setCheck("#cfg-player-hw", settings.PlayerHW);
    setCheck("#cfg-player-ontop", settings.PlayerOntop);
    setCheck("#cfg-autostart", settings.StartAtLogin);
    setVal("#cfg-airplay-name", settings.AirPlay_DeviceName || "");
    setVal("#cfg-airplay-fps", settings.AirPlay_FPS !== undefined ? settings.AirPlay_FPS : "");
    setVal("#cfg-airplay-res", settings.AirPlay_Resolution || "");
    setVal("#cfg-airplay-sink", settings.AirPlay_VideoSink || "");
    setVal("#cfg-airplay-path", settings.AirPlay_UxPlayPath || "");
    setCheck("#cfg-remote-enabled", settings.RemoteControl);
    setVal("#cfg-remote-pin", settings.RemoteControlPin || state.remotePin || "");
    renderRemoteUrls(Boolean(settings.RemoteControl));

    const blocked = new Set(Array.isArray(settings.Blocked_Interfaces) ? settings.Blocked_Interfaces : []);
    renderInterfaces(state.interfaces, blocked);
};

const syncFormToJson = () => {
    const current = readJsonSafely();
    if (current === null) {
        return;
    }
    const friendly = (document.querySelector("#cfg-friendly-name")?.value || "").trim();
    if (friendly) {
        current.DLNA_FriendlyName = friendly;
    }

    const portRaw = (document.querySelector("#cfg-port")?.value || "").trim();
    if (portRaw !== "") {
        const port = Number.parseInt(portRaw, 10);
        if (Number.isInteger(port) && port >= 0 && port <= 65535) {
            current.ApplicationPort = port;
        }
    }

    const volRaw = (document.querySelector("#cfg-volume")?.value || "").trim();
    if (volRaw !== "") {
        const vol = Number.parseInt(volRaw, 10);
        if (Number.isInteger(vol) && vol >= 0 && vol <= 100) {
            current.PlayerDefaultVolume = vol;
        }
    }

    const setBoolFlag = (key, selector) => {
        const el = document.querySelector(selector);
        if (el) {
            current[key] = el.checked ? 1 : 0;
        }
    };
    setBoolFlag("PlayerHW", "#cfg-player-hw");
    setBoolFlag("PlayerOntop", "#cfg-player-ontop");
    setBoolFlag("StartAtLogin", "#cfg-autostart");

    const blockedBoxes = document.querySelectorAll('#interface-list input[type="checkbox"]');
    if (blockedBoxes.length > 0) {
        current.Blocked_Interfaces = Array.from(blockedBoxes)
            .filter((box) => box.checked)
            .map((box) => box.value);
    }

    const setOrDeleteString = (key, selector) => {
        const val = (document.querySelector(selector)?.value || "").trim();
        if (val) {
            current[key] = val;
        } else {
            delete current[key];
        }
    };
    setOrDeleteString("AirPlay_DeviceName", "#cfg-airplay-name");
    setOrDeleteString("AirPlay_Resolution", "#cfg-airplay-res");
    setOrDeleteString("AirPlay_VideoSink", "#cfg-airplay-sink");
    setOrDeleteString("AirPlay_UxPlayPath", "#cfg-airplay-path");

    const remoteToggle = document.querySelector("#cfg-remote-enabled");
    if (remoteToggle) {
        current.RemoteControl = remoteToggle.checked ? 1 : 0;
        renderRemoteUrls(remoteToggle.checked);
    }
    const remotePin = (document.querySelector("#cfg-remote-pin")?.value || "").trim();
    if (remotePin) {
        current.RemoteControlPin = remotePin;
    } else {
        delete current.RemoteControlPin;
    }

    const fpsRaw = (document.querySelector("#cfg-airplay-fps")?.value || "").trim();
    if (fpsRaw !== "") {
        const fps = Number.parseInt(fpsRaw, 10);
        if (Number.isInteger(fps) && fps >= 0 && fps <= 255) {
            current.AirPlay_FPS = fps;
        }
    } else {
        delete current.AirPlay_FPS;
    }

    const textarea = document.querySelector("#settings-json");
    if (textarea) {
        textarea.value = JSON.stringify(current, null, 4);
    }
};

const loadInterfaces = async () => {
    const container = document.querySelector("#interface-list");
    renderEmpty(container, t("loadingInterfaces"));
    try {
        const data = await api("interfaces");
        state.interfaces = Array.isArray(data.interfaces) ? data.interfaces : [];
        const current = readJsonSafely() || {};
        const blocked = new Set(Array.isArray(current.Blocked_Interfaces) ? current.Blocked_Interfaces : []);
        renderInterfaces(state.interfaces, blocked);
    } catch (error) {
        renderEmpty(container, t("readFailed", { error: error.message }));
    }
};

const loadSettings = async () => {
    const textarea = document.querySelector("#settings-json");
    const message = document.querySelector("#settings-message");
    setMessage(message, t("reading"));
    try {
        const [settings, ifaceData] = await Promise.all([
            api("launch-param"),
            api("interfaces").catch(() => ({ interfaces: [] })),
        ]);
        state.interfaces = Array.isArray(ifaceData.interfaces) ? ifaceData.interfaces : [];
        textarea.value = JSON.stringify(settings, null, 4);
        populateSettingsForm(settings);
        setMessage(message, t("settingsLoaded"));
    } catch (error) {
        setMessage(message, t("readFailed", { error: error.message }), true);
    }
};

const formatSettings = () => {
    const textarea = document.querySelector("#settings-json");
    const message = document.querySelector("#settings-message");
    try {
        const parsed = JSON.parse(textarea.value);
        if (!parsed || Array.isArray(parsed) || typeof parsed !== "object") {
            throw new Error(t("jsonMustBeObject"));
        }
        textarea.value = JSON.stringify(parsed, null, 4);
        populateSettingsForm(parsed);
        setMessage(message, t("jsonFormatted"));
    } catch (error) {
        setMessage(message, t("jsonFormatError", { error: error.message }), true);
    }
};

const saveSettings = async () => {
    const textarea = document.querySelector("#settings-json");
    const message = document.querySelector("#settings-message");
    let settings;
    try {
        settings = JSON.parse(textarea.value);
        if (!settings || Array.isArray(settings) || typeof settings !== "object") {
            throw new Error(t("jsonMustBeObject"));
        }
    } catch (error) {
        setMessage(message, t("jsonFormatError", { error: error.message }), true);
        return;
    }

    setMessage(message, t("saving"));
    const body = new URLSearchParams({
        "save-launch-param": JSON.stringify(settings),
    });
    try {
        const response = await fetch("/", {
            method: "POST",
            credentials: "same-origin",
            headers: {
                "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
                "X-Macast-CSRF": state.csrfToken,
            },
            body,
        });
        if (!response.ok) {
            throw new Error(`HTTP ${response.status}`);
        }
        const result = await response.json();
        if (result.code !== 0) {
            throw new Error(result.message || t("saveFailed"));
        }
        await loadComponents();
        await loadSettings();
        setMessage(message, t("savedReloading"));
    } catch (error) {
        setMessage(message, t("saveInterrupted", { error: error.message }), true);
    }
};

const loadLog = async () => {
    const target = document.querySelector("#log-output");
    target.textContent = t("loadingLogs");
    try {
        const data = await api("log");
        target.textContent = data.logs || t("noLogs");
        target.scrollTop = target.scrollHeight;
    } catch (error) {
        target.textContent = t("readFailed", { error: error.message });
    }
};

const copyLog = async (button) => {
    const target = document.querySelector("#log-output");
    try {
        await navigator.clipboard.writeText(target.textContent || "");
        button.textContent = t("copied");
    } catch (error) {
        button.textContent = t("copyFailed");
    }
    window.setTimeout(() => {
        button.textContent = t("copy");
    }, 1500);
};

window.addEventListener("DOMContentLoaded", async () => {
    applyTranslations();

    document.querySelectorAll("[data-lang]").forEach((button) => {
        button.addEventListener("click", () => switchLanguage(button.dataset.lang));
    });
    document.querySelectorAll("[data-page]").forEach((button) => {
        button.addEventListener("click", () => activatePage(button.dataset.page));
    });
    document.querySelector("#refresh-components").addEventListener("click", loadComponents);
    const refreshStoreButton = document.querySelector("#refresh-store");
    if (refreshStoreButton) {
        refreshStoreButton.addEventListener("click", loadStore);
    }
    document.querySelector("#refresh-log").addEventListener("click", loadLog);
    const copyLogButton = document.querySelector("#copy-log");
    if (copyLogButton) {
        copyLogButton.addEventListener("click", () => copyLog(copyLogButton));
    }
    document.querySelector("#save-settings").addEventListener("click", saveSettings);
    const formatButton = document.querySelector("#format-settings");
    if (formatButton) {
        formatButton.addEventListener("click", formatSettings);
    }
    const reloadButton = document.querySelector("#reload-settings");
    if (reloadButton) {
        reloadButton.addEventListener("click", loadSettings);
    }
    const refreshIfacesButton = document.querySelector("#refresh-interfaces");
    if (refreshIfacesButton) {
        refreshIfacesButton.addEventListener("click", loadInterfaces);
    }

    [
        "#cfg-friendly-name",
        "#cfg-port",
        "#cfg-volume",
        "#cfg-airplay-name",
        "#cfg-airplay-fps",
        "#cfg-airplay-res",
        "#cfg-airplay-sink",
        "#cfg-airplay-path",
        "#cfg-remote-pin",
    ].forEach((selector) => {
        const input = document.querySelector(selector);
        if (input) {
            input.addEventListener("input", syncFormToJson);
        }
    });
    [
        "#cfg-player-hw",
        "#cfg-player-ontop",
        "#cfg-autostart",
        "#cfg-remote-enabled",
    ].forEach((selector) => {
        const toggle = document.querySelector(selector);
        if (toggle) {
            toggle.addEventListener("change", syncFormToJson);
        }
    });

    activatePage(new URLSearchParams(window.location.search).get("page"));
    try {
        await loadSession();
        await loadComponents();
        await loadStore();
    } catch (error) {
        setConnectionStatus(`${t("connectFailed")} · ${error.message}`, true);
    }
});
