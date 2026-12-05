package main

import "strings"

func tr(isEN bool, zh, en string) string {
	if isEN {
		return en
	}
	return zh
}

func trayPosLabels(isEN bool) []string {
	if isEN {
		return []string{"Top Left", "Bottom Left", "Top Right", "Bottom Right", "Center"}
	}
	return []string{"左上", "左下", "右上", "右下", "居中"}
}

func traySizeLabels(isEN bool) []string {
	if isEN {
		return []string{"Small", "Normal", "Large", "Auto", "Fullscreen"}
	}
	return []string{"小", "标准", "大", "自动", "全屏"}
}

func formatTrayTooltip(st trayMenuState, sep string, maxRunes int) string {
	tip := strings.TrimSpace(st.HeaderTitle)
	if tip == "" {
		tip = "CastDeck"
	}
	if addr := strings.TrimSpace(st.AddrLine); addr != "" {
		tip += sep + addr
	}
	if maxRunes > 0 {
		if runes := []rune(tip); len(runes) > maxRunes {
			tip = string(runes[:maxRunes])
		}
	}
	return tip
}
