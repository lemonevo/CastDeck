package nva

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	danmakuExistSeconds = 10.0
	danmakuResX         = 638
	danmakuResY         = 447
)

type danmakuXML struct {
	Items []danmakuEntry `xml:"d"`
}

type danmakuEntry struct {
	Attr string `xml:"p,attr"`
	Text string `xml:",chardata"`
}

// CleanDanmakuText escapes ASS control characters so dirty text cannot break subtitles.
func CleanDanmakuText(text string) string {
	r := strings.NewReplacer("\r", " ", "\n", " ", `\`, "／", "{", "（", "}", "）")
	return strings.TrimSpace(r.Replace(text))
}

// DanmakuFilePath returns a per-cid ASS subtitle file path inside configDir.
func DanmakuFilePath(configDir, cid string) string {
	var clean strings.Builder
	for _, r := range strings.TrimSpace(cid) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			clean.WriteRune(r)
		}
	}
	name := clean.String()
	if name == "" {
		return filepath.Join(configDir, "macast.ass")
	}
	return filepath.Join(configDir, "macast-danmaku-"+name+".ass")
}

// DownloadDanmaku fetches Bilibili XML danmaku for cid and saves a converted ASS file.
func DownloadDanmaku(client *http.Client, cid, outPath string) (string, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	apiURL := "https" + "://comment.bilibili.com/" + cid + ".xml"
	req, err := http.NewRequest(http.MethodGet, apiURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Macast")
	req.Header.Set("Referer", "https://www.bilibili.com/client")
	req.Header.Set("Origin", "https://www.bilibili.com")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("danmaku api http %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return "", err
	}
	raw, err = decompressDanmakuBody(raw, resp.Header.Get("Content-Encoding"))
	if err != nil {
		return "", err
	}
	ass, err := ConvertXMLToASS(raw, cid)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(outPath, []byte(ass), 0o644); err != nil {
		return "", err
	}
	return outPath, nil
}

// decompressDanmakuBody handles Bilibili's Content-Encoding: deflate (raw RFC 1951
// deflate or zlib-wrapped) as well as gzip, which Go's net/http does not decode
// automatically for deflate.
func decompressDanmakuBody(raw []byte, contentEncoding string) ([]byte, error) {
	enc := strings.ToLower(strings.TrimSpace(contentEncoding))
	if enc == "gzip" || (len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b) {
		gr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer gr.Close()
		return io.ReadAll(io.LimitReader(gr, 16*1024*1024))
	}
	if enc == "deflate" || (len(raw) > 0 && !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("<"))) {
		fr := flate.NewReader(bytes.NewReader(raw))
		if decoded, err := io.ReadAll(io.LimitReader(fr, 16*1024*1024)); err == nil && len(decoded) > 0 {
			_ = fr.Close()
			return decoded, nil
		}
		_ = fr.Close()
		if zr, err := zlib.NewReader(bytes.NewReader(raw)); err == nil {
			decoded, zerr := io.ReadAll(io.LimitReader(zr, 16*1024*1024))
			_ = zr.Close()
			if zerr == nil && len(decoded) > 0 {
				return decoded, nil
			}
		}
	}
	return raw, nil
}

func sanitizeXMLBytes(raw []byte) []byte {
	out := make([]byte, 0, len(raw))
	for _, b := range raw {
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
			continue
		}
		out = append(out, b)
	}
	return out
}

// ConvertXMLToASS parses Bilibili XML danmaku bytes and renders an ASS subtitle document.
func ConvertXMLToASS(raw []byte, cid string) (string, error) {
	var parsed danmakuXML
	dec := xml.NewDecoder(bytes.NewReader(sanitizeXMLBytes(raw)))
	dec.Strict = false
	if err := dec.Decode(&parsed); err != nil {
		return "", err
	}

	type parsedDM struct {
		start  float64
		dmType int
		size   int
		color  int
		layer  int
		id     string
		text   string
	}

	items := make([]parsedDM, 0, len(parsed.Items))
	for _, entry := range parsed.Items {
		text := CleanDanmakuText(entry.Text)
		if text == "" {
			continue
		}
		fields := strings.Split(entry.Attr, ",")
		if len(fields) < 8 {
			continue
		}
		start, err := strconv.ParseFloat(fields[0], 64)
		if err != nil || start < 0 {
			continue
		}
		dmType, err := strconv.Atoi(fields[1])
		if err != nil || dmType >= 7 {
			continue
		}
		sizeF, err := strconv.ParseFloat(fields[2], 64)
		if err != nil {
			sizeF = 25
		}
		color, err := strconv.Atoi(fields[3])
		if err != nil {
			color = 16777215
		}
		layer, _ := strconv.Atoi(fields[5])
		items = append(items, parsedDM{
			start:  start,
			dmType: dmType,
			size:   int(sizeF),
			color:  color,
			layer:  layer,
			id:     strings.ReplaceAll(fields[7], ",", ""),
			text:   text,
		})
	}

	sort.Slice(items, func(i, j int) bool { return items[i].start < items[j].start })

	lines := danmakuResY / 25
	layers := make([][]float64, 4)
	for i := range layers {
		layers[i] = make([]float64, lines)
		for j := range layers[i] {
			layers[i][j] = -1
		}
	}

	var b strings.Builder
	b.WriteString("[Script Info]\n")
	b.WriteString("Title: 弹幕\n")
	b.WriteString("ScriptType: V4.00+\n")
	b.WriteString("Collisions: Normal\n")
	b.WriteString(fmt.Sprintf("PlayResX: %d\nPlayResY: %d\n", danmakuResX, danmakuResY))
	b.WriteString("PlayDepth: 8\nTimer: 100.0\nWrapStyle: 2\n\n")
	b.WriteString("[v4+ Styles]\n")
	b.WriteString("Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n")
	b.WriteString("Style: dark, sans-serif, 25, &H36FFFFFF, &H36FFFFFF, &H36000000, &H36000000, 1, 0, 0, 0, 100, 100, 0.00, 0.00, 1, 1, 0, 7, 0, 0, 0, 0\n")
	b.WriteString("Style: light, sans-serif, 25, &H36FFFFFF, &H36FFFFFF, &H36FFFFFF, &H36000000, 1, 0, 0, 0, 100, 100, 0.00, 0.00, 1, 1, 0, 7, 0, 0, 0, 0\n\n")
	b.WriteString("[Events]\n")
	b.WriteString("Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")

	for _, dm := range items {
		layerIdx := dm.layer
		if layerIdx < 0 || layerIdx > 1 {
			layerIdx = 1
		}
		y := -100
		var pos string
		switch dm.dmType {
		case 5: // top
			layerIdx = 2
			for idx, endT := range layers[layerIdx] {
				if dm.start < endT {
					continue
				}
				layers[layerIdx][idx] = dm.start + danmakuExistSeconds
				y = idx * 25
				break
			}
			pos = fmt.Sprintf(`\an8\pos(%d,%d)`, danmakuResX/2, y)
		case 4: // bottom
			layerIdx = 3
			for idx, endT := range layers[layerIdx] {
				if dm.start < endT {
					continue
				}
				layers[layerIdx][idx] = dm.start + danmakuExistSeconds
				y = danmakuResY - idx*25
				break
			}
			pos = fmt.Sprintf(`\an2\pos(%d,%d)`, danmakuResX/2, y)
		default: // scrolling
			length := len([]rune(dm.text)) * dm.size
			textTime := (float64(danmakuResX) * danmakuExistSeconds) / float64(danmakuResX+length)
			for idx, endT := range layers[layerIdx] {
				if dm.start+textTime < endT {
					continue
				}
				layers[layerIdx][idx] = dm.start + danmakuExistSeconds
				y = idx * 25
				break
			}
			pos = fmt.Sprintf(`\move(%d,%d,%d,%d)`, danmakuResX, y, -length, y)
		}
		if dm.size == 18 {
			pos += `\fs18`
		} else if dm.size == 36 {
			pos += `\fs36`
		}

		style, colorTag := assColorStyle(dm.color)
		b.WriteString(fmt.Sprintf(
			"Dialogue: %d,%s,%s,%s,%s,0000,0000,0000,,{%s%s}%s\n",
			dm.layer,
			formatASSTime(dm.start),
			formatASSTime(dm.start+danmakuExistSeconds),
			style,
			dm.id,
			pos,
			colorTag,
			dm.text,
		))
	}
	return b.String(), nil
}

func assColorStyle(colorInt int) (string, string) {
	if colorInt == 16777215 {
		return "dark", ""
	}
	hexStr := fmt.Sprintf("%06x", colorInt&0xffffff)
	r := (colorInt >> 16) & 0xff
	g := (colorInt >> 8) & 0xff
	b := colorInt & 0xff
	gray := (r*299 + g*587 + b*114) / 1000
	style := "dark"
	if gray < 60 {
		style = "light"
	}
	bgr := hexStr[4:6] + hexStr[2:4] + hexStr[0:2]
	return style, `\c&H` + bgr + `&`
}

func formatASSTime(t float64) string {
	sec := int(t)
	cs := int(t*100) % 100
	return fmt.Sprintf("%d:%02d:%02d.%02d", sec/3600, (sec%3600)/60, sec%60, cs)
}
