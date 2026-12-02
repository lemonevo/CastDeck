package nva

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// QualityOption describes one selectable video quality returned by the NVA API.
type QualityOption struct {
	Quality     int    `json:"quality"`
	Description string `json:"description"`
	DisplayDesc string `json:"displayDesc"`
	Superscript string `json:"superscript"`
	NeedVIP     bool   `json:"needVip"`
	NeedLogin   bool   `json:"needLogin"`
}

// QualitySummary mirrors the NVA OnQnSwitch payload expected by mobile clients.
type QualitySummary struct {
	CurQn         int             `json:"curQn"`
	SupportQnList []QualityOption `json:"supportQnList"`
	UserDesireQn  int             `json:"userDesireQn"`
}

// PlayURLRequest holds parameters for querying the NVA TV playurl endpoint.
type PlayURLRequest struct {
	APIEndpoint string
	AccessKey   string
	AID         string
	OID         string
	CID         string
	PlayURLType int
	DesireQn    int
	AppKey      string
	AppSecret   string
}

// PlayURLResult holds the resolved video/audio URLs and quality metadata.
type PlayURLResult struct {
	VideoURL string
	AudioURL string
	Quality  QualitySummary
}

const (
	defaultNVAAppKey = "4ebafd7c4951b366"
	defaultNVAAppSec = "8cb98205e9b2ad3669aad0fce12a4c13"
)

func resolveAppCredentials(appKey, appSecret string) (string, string) {
	if strings.TrimSpace(appKey) == "" {
		appKey = strings.TrimSpace(os.Getenv("MACAST_NVA_APPKEY"))
	}
	if appKey == "" {
		appKey = defaultNVAAppKey
	}
	if strings.TrimSpace(appSecret) == "" {
		appSecret = strings.TrimSpace(os.Getenv("MACAST_NVA_APPSEC"))
	}
	if appSecret == "" {
		appSecret = defaultNVAAppSec
	}
	return appKey, appSecret
}

// SignParams signs query parameters with MD5(sorted_query + appSecret).
func SignParams(params map[string]string, ts int64, appKey, appSecret string) string {
	copied := make(map[string]string, len(params)+2)
	for k, v := range params {
		copied[k] = v
	}
	if appKey != "" {
		copied["appkey"] = appKey
	}
	copied["ts"] = strconv.FormatInt(ts, 10)

	keys := make([]string, 0, len(copied))
	for k := range copied {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+url.QueryEscape(copied[k]))
	}
	query := strings.Join(parts, "&")
	sum := md5.Sum([]byte(query + appSecret))
	return query + "&sign=" + hex.EncodeToString(sum[:])
}

// FetchPlayURL tries DASH (fnval=16) first for 1080P+ support, falling back to merged FLV/live.
func FetchPlayURL(client *http.Client, req PlayURLRequest) (*PlayURLResult, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	for _, fnval := range []int{16, 0} {
		res, err := requestPlayURLOnce(client, req, fnval)
		if err == nil && res != nil && res.VideoURL != "" {
			return res, nil
		}
	}
	return nil, fmt.Errorf("failed to resolve play url for cid=%s", req.CID)
}

func requestPlayURLOnce(client *http.Client, req PlayURLRequest, fnval int) (*PlayURLResult, error) {
	appKey, appSec := resolveAppCredentials(req.AppKey, req.AppSecret)
	endpoint := strings.TrimSpace(req.APIEndpoint)
	if endpoint == "" {
		endpoint = strings.TrimSpace(os.Getenv("MACAST_NVA_PLAYURL_API"))
	}
	if endpoint == "" {
		endpoint = (&url.URL{Scheme: "https", Host: "api.bilibili.com", Path: "/x/tv/playurl"}).String()
	}

	params := map[string]string{
		"access_key":        req.AccessKey,
		"actionKey":         "appkey",
		"build":             "36700100",
		"cid":               req.CID,
		"fourk":             "1",
		"is_proj":           "1",
		"mobile_access_key": req.AccessKey,
		"object_id":         req.OID,
		"ogv_aid":           req.AID,
		"platform":          "ios",
		"playurl_type":      strconv.Itoa(req.PlayURLType),
		"protocol":          "0",
		"qn":                strconv.Itoa(req.DesireQn),
	}
	if fnval > 0 {
		params["fnval"] = strconv.Itoa(fnval)
	}
	signedQuery := SignParams(params, time.Now().Unix(), appKey, appSec)
	fullURL := endpoint + "?" + signedQuery

	httpReq, err := http.NewRequest(http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("User-Agent", "Macast")

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	return ParsePlayURLResponse(body, req.DesireQn)
}

// ParsePlayURLResponse decodes a playurl JSON payload, preferring DASH video+audio tracks.
func ParsePlayURLResponse(body []byte, desireQn int) (*PlayURLResult, error) {
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Quality           int      `json:"quality"`
			AcceptQuality     []int    `json:"accept_quality"`
			AcceptDescription []string `json:"accept_description"`
			SupportFormats    []struct {
				Quality        int    `json:"quality"`
				NewDescription string `json:"new_description"`
				DisplayDesc    string `json:"display_desc"`
				Superscript    string `json:"superscript"`
			} `json:"support_formats"`
			QnExtras []struct {
				Qn        int  `json:"qn"`
				NeedVIP   bool `json:"need_vip"`
				NeedLogin bool `json:"need_login"`
			} `json:"qn_extras"`
			Dash struct {
				Video []struct {
					ID      int    `json:"id"`
					BaseURL string `json:"base_url"`
				} `json:"video"`
				Audio []struct {
					ID      int    `json:"id"`
					BaseURL string `json:"base_url"`
				} `json:"audio"`
			} `json:"dash"`
			Durl []struct {
				URL string `json:"url"`
			} `json:"durl"`
			LiveMobile struct {
				Stream string `json:"stream"`
			} `json:"live_mobile"`
			LiveStream struct {
				FLV []string `json:"flv"`
			} `json:"live_stream"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	if parsed.Code != 0 {
		return nil, fmt.Errorf("playurl api error %d: %s", parsed.Code, parsed.Message)
	}

	qnMap := map[int]*QualityOption{}
	ensure := func(q int) *QualityOption {
		if opt, ok := qnMap[q]; ok {
			return opt
		}
		opt := &QualityOption{Quality: q}
		qnMap[q] = opt
		return opt
	}
	for _, ex := range parsed.Data.QnExtras {
		opt := ensure(ex.Qn)
		opt.NeedVIP = ex.NeedVIP
		opt.NeedLogin = ex.NeedLogin
	}
	for _, sf := range parsed.Data.SupportFormats {
		opt := ensure(sf.Quality)
		opt.Description = sf.NewDescription
		opt.DisplayDesc = sf.DisplayDesc
		opt.Superscript = "Macast " + sf.Superscript
	}
	for i, q := range parsed.Data.AcceptQuality {
		opt := ensure(q)
		if i < len(parsed.Data.AcceptDescription) && opt.Description == "" {
			opt.Description = parsed.Data.AcceptDescription[i]
			opt.DisplayDesc = parsed.Data.AcceptDescription[i]
		}
	}
	qList := make([]QualityOption, 0, len(qnMap))
	for _, opt := range qnMap {
		qList = append(qList, *opt)
	}
	sort.Slice(qList, func(i, j int) bool { return qList[i].Quality > qList[j].Quality })

	result := &PlayURLResult{
		Quality: QualitySummary{
			CurQn:         parsed.Data.Quality,
			SupportQnList: qList,
			UserDesireQn:  desireQn,
		},
	}

	if len(parsed.Data.Dash.Video) > 0 && len(parsed.Data.Dash.Audio) > 0 {
		bestV := parsed.Data.Dash.Video[0]
		matched := false
		for _, v := range parsed.Data.Dash.Video {
			if v.ID == desireQn {
				bestV = v
				matched = true
				break
			}
			if !matched && v.ID > bestV.ID {
				bestV = v
			}
		}
		bestA := parsed.Data.Dash.Audio[0]
		for _, a := range parsed.Data.Dash.Audio {
			if a.ID > bestA.ID {
				bestA = a
			}
		}
		result.VideoURL = bestV.BaseURL
		result.AudioURL = bestA.BaseURL
		result.Quality.CurQn = bestV.ID
		return result, nil
	}

	if len(parsed.Data.Durl) > 0 && parsed.Data.Durl[0].URL != "" {
		result.VideoURL = parsed.Data.Durl[0].URL
		return result, nil
	}
	if parsed.Data.LiveMobile.Stream != "" {
		result.VideoURL = parsed.Data.LiveMobile.Stream
		return result, nil
	}
	if len(parsed.Data.LiveStream.FLV) > 0 {
		result.VideoURL = parsed.Data.LiveStream.FLV[0]
		return result, nil
	}
	return nil, fmt.Errorf("no playable stream in response")
}

// EpisodeItem describes one playable episode in a Bilibili multi-part or bangumi playlist.
type EpisodeItem struct {
	OID        string
	EPID       int
	CID        string
	AID        string
	Title      string
	IsPortrait bool
}

// FetchVideoInfo queries /x/tv/card/view_v2 for episode list and series title.
func FetchVideoInfo(client *http.Client, epid, seasonID int, oid, currentCID string) (string, []EpisodeItem, int, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	cardType := "1"
	objID := oid
	if epid != 0 {
		cardType = "2"
		objID = strconv.Itoa(seasonID)
	}
	q := url.Values{
		"auto_play": {"0"},
		"build":     {"106400"},
		"card_type": {cardType},
		"fourk":     {"0"},
		"is_ad":     {"false"},
		"mobi_app":  {"android_tv_yst"},
		"object_id": {objID},
		"view_type": {"2"},
	}
	u := url.URL{
		Scheme:   "https",
		Host:     "api.bilibili.com",
		Path:     "/x/tv/card/view_v2",
		RawQuery: q.Encode(),
	}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return "", nil, 0, err
	}
	req.Header.Set("User-Agent", "Macast")

	resp, err := client.Do(req)
	if err != nil {
		return "", nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return "", nil, 0, err
	}
	return ParseVideoInfoResponse(body, currentCID)
}

// ParseVideoInfoResponse decodes /x/tv/card/view_v2 JSON into an ordered episode list.
func ParseVideoInfoResponse(body []byte, currentCID string) (string, []EpisodeItem, int, error) {
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Title    string `json:"title"`
			AutoPlay struct {
				CIDList []struct {
					AID         any    `json:"aid"`
					Title       string `json:"title"`
					LongTitle   string `json:"long_title"`
					IsPortrait  bool   `json:"is_portrait"`
					PlayURLArgs struct {
						ObjectID any `json:"object_id"`
						CID      any `json:"cid"`
					} `json:"playurl_args"`
				} `json:"cid_list"`
			} `json:"auto_play"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", nil, 0, err
	}
	if parsed.Code != 0 {
		return "", nil, 0, fmt.Errorf("view_v2 api error %d: %s", parsed.Code, parsed.Message)
	}
	items := make([]EpisodeItem, 0, len(parsed.Data.AutoPlay.CIDList))
	idx := 0
	for i, ep := range parsed.Data.AutoPlay.CIDList {
		title := ep.Title
		if strings.TrimSpace(ep.LongTitle) != "" {
			title = ep.LongTitle
		}
		cidStr := strings.TrimSpace(fmt.Sprint(ep.PlayURLArgs.CID))
		oidStr := strings.TrimSpace(fmt.Sprint(ep.PlayURLArgs.ObjectID))
		aidStr := strings.TrimSpace(fmt.Sprint(ep.AID))
		epidVal, _ := strconv.Atoi(oidStr)
		items = append(items, EpisodeItem{
			OID:        oidStr,
			EPID:       epidVal,
			CID:        cidStr,
			AID:        aidStr,
			Title:      title,
			IsPortrait: ep.IsPortrait,
		})
		if currentCID != "" && cidStr == currentCID {
			idx = i
		}
	}
	return parsed.Data.Title, items, idx, nil
}
