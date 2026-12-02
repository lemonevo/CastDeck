"use strict";

const REMOTE_I18N = {
    zh: {
        needPin: "请输入配对码连接",
        connected: "已连接局域网遥控",
        changePin: "切换配对码",
        pinTitle: "配对验证",
        pinHint: "在电脑端 CastDeck 高级设置页查看 6 位配对码。",
        connect: "连接",
        castTitle: "推送链接播放",
        optionalTitle: "标题（可选）",
        castBtn: "推送播放",
        nowPlaying: "正在播放",
        play: "播放",
        pause: "暂停",
        stop: "停止",
        volume: "音量",
        badPin: "配对码错误或遥控功能未开启",
        needUrl: "请输入有效的 http/https 媒体链接",
        castSent: "已推送到电脑播放",
        actionFailed: "操作失败",
    },
    en: {
        needPin: "Enter PIN to connect",
        connected: "Connected to LAN Remote",
        changePin: "Switch PIN",
        pinTitle: "Pairing",
        pinHint: "Find the 6-digit PIN in CastDeck Advanced Settings on your computer.",
        connect: "Connect",
        castTitle: "Cast Media URL",
        optionalTitle: "Title (optional)",
        castBtn: "Cast",
        nowPlaying: "Now Playing",
        play: "Play",
        pause: "Pause",
        stop: "Stop",
        volume: "Volume",
        badPin: "Invalid PIN or remote control is disabled",
        needUrl: "Please enter a valid http/https media URL",
        castSent: "Sent to computer for playback",
        actionFailed: "Action failed",
    },
};

const lang = String(navigator.language || "en").toLowerCase().startsWith("zh") ? "zh" : "en";
const rt = (key) => (REMOTE_I18N[lang] && REMOTE_I18N[lang][key]) || REMOTE_I18N.en[key] || key;

const remoteState = {
    pin: window.localStorage.getItem("macast_remote_pin") || "",
    durationSec: 0,
    positionSec: 0,
    pollTimer: null,
    draggingSeek: false,
    draggingVol: false,
};

const toSeconds = (hms) => {
    const parts = String(hms || "00:00:00").split(":").map((n) => parseInt(n, 10) || 0);
    if (parts.length < 3) {
        return 0;
    }
    return parts[0] * 3600 + parts[1] * 60 + parts[2];
};

const toHMS = (total) => {
    const sec = Math.max(0, Math.floor(total));
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = sec % 60;
    return [h, m, s].map((v) => String(v).padStart(2, "0")).join(":");
};

const applyRemoteI18n = () => {
    document.documentElement.lang = lang === "zh" ? "zh-CN" : "en";
    document.querySelectorAll("[data-i18n]").forEach((el) => {
        el.textContent = rt(el.dataset.i18n);
    });
    document.querySelectorAll("[data-i18n-placeholder]").forEach((el) => {
        el.placeholder = rt(el.dataset.i18nPlaceholder);
    });
};

const setMsg = (id, text, isError = false) => {
    const el = document.querySelector(id);
    if (!el) {
        return;
    }
    el.textContent = text;
    el.classList.toggle("error", isError);
};

const remoteGet = async () => {
    const response = await fetch("/remote-api", {
        cache: "no-store",
        headers: { "X-Macast-Remote-Pin": remoteState.pin },
    });
    if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
    }
    return response.json();
};

const remotePost = async (payload) => {
    const response = await fetch("/remote-api", {
        method: "POST",
        headers: {
            "Content-Type": "application/json;charset=UTF-8",
            "X-Macast-Remote-Pin": remoteState.pin,
        },
        body: JSON.stringify(payload),
    });
    if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
    }
    const result = await response.json();
    if (result.code !== 0) {
        throw new Error(result.message || rt("actionFailed"));
    }
    return result;
};

const updateView = (data) => {
    if (data.friendly_name) {
        document.querySelector("#device-name").textContent = data.friendly_name;
    }
    document.querySelector("#now-title").textContent = data.title || "-";
    document.querySelector("#now-state").textContent = data.state || "STOPPED";
    remoteState.positionSec = toSeconds(data.position);
    remoteState.durationSec = toSeconds(data.duration);
    document.querySelector("#time-pos").textContent = data.position || "00:00:00";
    document.querySelector("#time-dur").textContent = data.duration || "00:00:00";

    const seek = document.querySelector("#seek-slider");
    if (!remoteState.draggingSeek) {
        seek.max = String(Math.max(remoteState.durationSec, 1));
        seek.value = String(Math.min(remoteState.positionSec, Math.max(remoteState.durationSec, 1)));
    }
    const vol = document.querySelector("#vol-slider");
    const volVal = document.querySelector("#vol-val");
    if (!remoteState.draggingVol && typeof data.volume === "number") {
        vol.value = String(data.volume);
        volVal.textContent = `${data.volume}%`;
    }
};

const pollStatus = async () => {
    try {
        const data = await remoteGet();
        updateView(data);
    } catch (error) {
        // Ignore transient poll errors
    }
};

const showConnected = (data) => {
    window.localStorage.setItem("macast_remote_pin", remoteState.pin);
    document.querySelector("#pin-card").hidden = true;
    document.querySelector("#remote-main").hidden = false;
    document.querySelector("#btn-logout").hidden = false;
    document.querySelector("#conn-state").textContent = rt("connected");
    updateView(data);
    if (remoteState.pollTimer) {
        window.clearInterval(remoteState.pollTimer);
    }
    remoteState.pollTimer = window.setInterval(pollStatus, 2000);
};

const tryConnect = async (pin) => {
    remoteState.pin = String(pin || "").trim();
    if (!remoteState.pin) {
        setMsg("#pin-msg", rt("badPin"), true);
        return;
    }
    setMsg("#pin-msg", "");
    try {
        const data = await remoteGet();
        showConnected(data);
    } catch (error) {
        setMsg("#pin-msg", rt("badPin"), true);
    }
};

window.addEventListener("DOMContentLoaded", () => {
    applyRemoteI18n();

    const pinInput = document.querySelector("#pin-input");
    document.querySelector("#btn-connect").addEventListener("click", () => tryConnect(pinInput.value));
    pinInput.addEventListener("keydown", (event) => {
        if (event.key === "Enter") {
            tryConnect(pinInput.value);
        }
    });

    document.querySelector("#btn-logout").addEventListener("click", () => {
        if (remoteState.pollTimer) {
            window.clearInterval(remoteState.pollTimer);
            remoteState.pollTimer = null;
        }
        window.localStorage.removeItem("macast_remote_pin");
        remoteState.pin = "";
        document.querySelector("#pin-card").hidden = false;
        document.querySelector("#remote-main").hidden = true;
        document.querySelector("#btn-logout").hidden = true;
        document.querySelector("#conn-state").textContent = rt("needPin");
    });

    document.querySelector("#btn-cast").addEventListener("click", async () => {
        const url = document.querySelector("#cast-url").value.trim();
        const title = document.querySelector("#cast-title").value.trim();
        if (!/^https?:\/\//i.test(url)) {
            setMsg("#cast-msg", rt("needUrl"), true);
            return;
        }
        try {
            await remotePost({ action: "cast", url, title });
            setMsg("#cast-msg", rt("castSent"));
            pollStatus();
        } catch (error) {
            setMsg("#cast-msg", `${rt("actionFailed")}: ${error.message}`, true);
        }
    });

    document.querySelector("#btn-play").addEventListener("click", () => remotePost({ action: "play" }).then(pollStatus).catch(() => {}));
    document.querySelector("#btn-pause").addEventListener("click", () => remotePost({ action: "pause" }).then(pollStatus).catch(() => {}));
    document.querySelector("#btn-stop").addEventListener("click", () => remotePost({ action: "stop" }).then(pollStatus).catch(() => {}));
    document.querySelector("#btn-back").addEventListener("click", () => {
        const next = Math.max(0, remoteState.positionSec - 15);
        remotePost({ action: "seek", position: toHMS(next) }).then(pollStatus).catch(() => {});
    });
    document.querySelector("#btn-fwd").addEventListener("click", () => {
        const next = remoteState.durationSec > 0
            ? Math.min(remoteState.durationSec, remoteState.positionSec + 15)
            : remoteState.positionSec + 15;
        remotePost({ action: "seek", position: toHMS(next) }).then(pollStatus).catch(() => {});
    });

    const seekSlider = document.querySelector("#seek-slider");
    seekSlider.addEventListener("pointerdown", () => { remoteState.draggingSeek = true; });
    seekSlider.addEventListener("input", () => {
        document.querySelector("#time-pos").textContent = toHMS(Number(seekSlider.value));
    });
    seekSlider.addEventListener("change", () => {
        remoteState.draggingSeek = false;
        remotePost({ action: "seek", position: toHMS(Number(seekSlider.value)) }).then(pollStatus).catch(() => {});
    });

    const volSlider = document.querySelector("#vol-slider");
    volSlider.addEventListener("pointerdown", () => { remoteState.draggingVol = true; });
    volSlider.addEventListener("input", () => {
        document.querySelector("#vol-val").textContent = `${volSlider.value}%`;
    });
    volSlider.addEventListener("change", () => {
        remoteState.draggingVol = false;
        remotePost({ action: "volume", value: parseInt(volSlider.value, 10) }).then(pollStatus).catch(() => {});
    });

    if (remoteState.pin) {
        pinInput.value = remoteState.pin;
        tryConnect(remoteState.pin);
    }
});
