package music

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// QiShui 汽水音乐（抖音音乐）。
//
// 按歌名搜索使用 PC 端 /luna/pc/search/mixed；
// 按 track_id 解析优先使用 H5 /luna/h5/seo_track，分享页 SSR 作为兜底。
// 两者都不需要账号 Cookie；如果 PC 搜索要求签名头，可通过环境变量传入。
type QiShui struct{}

const (
	qiShuiSearchPage      = "https://music.douyin.com/qishui/search?keyword="
	qiShuiTrackPage       = "https://music.douyin.com/qishui/share/track?track_id="
	qiShuiPCSearchMixed   = "https://api.qishui.com/luna/pc/search/mixed"
	qiShuiPCSearchTrack   = "https://api.qishui.com/luna/pc/search/track"
	qiShuiH5TrackEndpoint = "https://beta-luna.douyin.com/luna/h5/seo_track"
)

var (
	qiShuiTrackIDRe = regexp.MustCompile(`(?:track_id|trackId|song_id)["']?\s*[:=]\s*["']?(\d{10,25})`)
	qiShuiRenderRe  = regexp.MustCompile(`(?is)id=["']RENDER_DATA["'][^>]*>(.*?)</script>`)
	qiShuiRouterRe  = regexp.MustCompile(`(?is)_ROUTER_DATA\s*=\s*(\{.*?\})\s*;?\s*</script>`)
	audioURLRe      = regexp.MustCompile(`https?://[^"'\s\\]*douyinvod\.com[^"'\s\\]*`)
	coverURLRe      = regexp.MustCompile(`https?://[^"'\s\\]*(?:douyinpic|byteimg)\.com[^"'\s\\]*`)
	krcLineRe       = regexp.MustCompile(`^\[(\d+),(\d+)\](.*)$`)
	krcTokenRe      = regexp.MustCompile(`<(\d+),(\d+),(\d+)>([^<]*)`)
)

// Source 实现 Searcher。
func (QiShui) Source() string { return "qishui" }

// Name 实现 Searcher。
func (QiShui) Name() string { return "汽水音乐" }

// NeedCookie 实现 Searcher。
func (QiShui) NeedCookie() bool { return false }

// Search 实现 Searcher：按歌名调用 PC 搜索接口拿到 track_id，再解析详情。
func (QiShui) Search(ctx context.Context, keyword, singer, cookie string) (*Result, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, ErrNotFound
	}

	candidate, err := qiShuiPCSearch(ctx, keyword, singer, cookie)
	if err != nil {
		return nil, err
	}
	result, err := (QiShui{}).Detail(ctx, candidate.ID, cookie)
	if err != nil {
		return nil, err
	}
	if result.Title == "" {
		result.Title = candidate.Title
	}
	if result.Singer == "" {
		result.Singer = candidate.Singer
	}
	return result, nil
}

// ExtractTrackID 从裸 ID 或分享链接中提取 track_id。
func ExtractTrackID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if isDigits(raw) && len(raw) >= 10 {
		return raw
	}
	if m := findTrackID(raw); m != "" {
		return m
	}
	// 形如 .../track/7531954496243927057
	for _, seg := range strings.Split(strings.ReplaceAll(raw, `\/`, "/"), "/") {
		if isDigits(seg) && len(seg) >= 10 {
			return seg
		}
	}
	return ""
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Detail 按 track_id 解析歌曲信息。优先 H5 SEO 接口，失败时回退分享页 SSR。
func (QiShui) Detail(ctx context.Context, trackID, cookie string) (*Result, error) {
	trackID = strings.TrimSpace(trackID)
	if trackID == "" {
		return nil, ErrNotFound
	}
	if result, err := qiShuiH5Detail(ctx, trackID, cookie); err == nil && result != nil && result.MusicURL != "" {
		return result, nil
	}
	return qiShuiShareDetail(ctx, trackID, cookie)
}

// qiShuiCandidate 是 PC 搜索结果里的候选曲目。
type qiShuiCandidate struct {
	ID     string
	Title  string
	Singer string
}

func qiShuiPCSearch(ctx context.Context, keyword, singer, cookie string) (*qiShuiCandidate, error) {
	var (
		lastErr  error
		sawValid bool
	)
	for _, endpoint := range []string{qiShuiPCSearchMixed, qiShuiPCSearchTrack} {
		query := qiShuiPCParams(keyword)
		data, err := getJSON(ctx, endpoint+"?"+query.Encode(), cookie, qiShuiPCHeaders())
		if err != nil {
			lastErr = err
			continue
		}
		sawValid = true
		if candidate := firstQishuiCandidate(data, singer); candidate != nil {
			return candidate, nil
		}
	}
	// 任一端点返回了合法 JSON 但没有曲目，按“未找到”处理；
	// 全部网络/解析失败时才向上抛错误。
	if sawValid {
		return nil, ErrNotFound
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrNotFound
}

// qiShuiPCParams 按 LunaPC 客户端格式构造搜索参数。
func qiShuiPCParams(keyword string) url.Values {
	deviceID := envOr("QISHUI_DEVICE_ID", "3860883860883860")
	installID := envOr("QISHUI_INSTALL_ID", "2901012901012901")
	fp := envOr("QISHUI_FP", deviceID)

	q := url.Values{}
	q.Set("aid", "386088")
	q.Set("app_name", "luna_pc")
	q.Set("region", "cn")
	q.Set("geo_region", "cn")
	q.Set("os_region", "cn")
	q.Set("device_id", deviceID)
	q.Set("iid", installID)
	q.Set("version_name", "3.0.0")
	q.Set("version_code", "30000000")
	q.Set("channel", "official")
	q.Set("build_mode", "master")
	q.Set("ac", "wifi")
	q.Set("tz_name", "Asia/Shanghai")
	q.Set("device_platform", "windows")
	q.Set("device_type", "Windows")
	q.Set("os_version", "Windows 11")
	q.Set("fp", fp)
	q.Set("q", keyword)
	q.Set("cursor", "0")
	q.Set("search_method", "input")
	return q
}

func qiShuiPCHeaders() map[string]string {
	headers := map[string]string{
		"User-Agent":   "LunaPC/3.0.0(290101097)",
		"Content-Type": "application/json; charset=utf-8",
		"Accept":       "application/json, text/plain, */*",
	}
	if v := os.Getenv("QISHUI_X_HELIOS"); v != "" {
		headers["X-Helios"] = v
	}
	if v := os.Getenv("QISHUI_X_MEDUSA"); v != "" {
		headers["X-Medusa"] = v
	}
	return headers
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// firstQishuiCandidate 从搜索响应的任意嵌套层里找第一个曲目 ID。
func firstQishuiCandidate(data map[string]interface{}, preferSinger string) *qiShuiCandidate {
	var candidates []qiShuiCandidate
	seen := make(map[string]bool)

	var visit func(interface{})
	visit = func(v interface{}) {
		switch node := v.(type) {
		case map[string]interface{}:
			if candidate := qiShuiCandidateFromMap(node); candidate != nil && !seen[candidate.ID] {
				seen[candidate.ID] = true
				candidates = append(candidates, *candidate)
			}
			for _, child := range node {
				visit(child)
			}
		case []interface{}:
			for _, child := range node {
				visit(child)
			}
		}
	}
	visit(data)
	if len(candidates) == 0 {
		return nil
	}

	if preferSinger != "" {
		want := strings.ToLower(strings.TrimSpace(preferSinger))
		for _, candidate := range candidates {
			got := strings.ToLower(candidate.Singer)
			if got != "" && (strings.Contains(got, want) || strings.Contains(want, got)) {
				return &candidate
			}
		}
	}
	return &candidates[0]
}

func qiShuiCandidateFromMap(node map[string]interface{}) *qiShuiCandidate {
	id := str(node["id"])
	if id == "" {
		id = str(node["track_id"])
	}
	title := str(node["name"])
	if title == "" {
		title = str(node["trackName"])
	}
	if id == "" || title == "" {
		return nil
	}
	// 排除艺术家、歌单等同名对象。
	if node["artists"] == nil && node["album"] == nil && node["duration"] == nil && node["vid"] == nil {
		return nil
	}

	names := make([]string, 0, 2)
	for _, item := range arr(node["artists"]) {
		artist := obj(item)
		if name := str(artist["name"]); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		if name := deepFindString(node, []string{"artistName", "singer", "author"}); name != "" {
			names = append(names, name)
		}
	}
	return &qiShuiCandidate{ID: id, Title: title, Singer: strings.Join(names, "/")}
}

// qiShuiH5Detail 用 H5 SEO 接口按 track_id 解析完整歌曲信息。
func qiShuiH5Detail(ctx context.Context, trackID, cookie string) (*Result, error) {
	query := url.Values{}
	query.Set("track_id", trackID)
	query.Set("device_platform", "web")
	data, err := getJSON(ctx, qiShuiH5TrackEndpoint+"?"+query.Encode(), cookie, map[string]string{
		"Referer": "https://music.douyin.com/",
	})
	if err != nil {
		return nil, err
	}

	track := obj(dig(data, "seo_track", "track"))
	if track == nil {
		return nil, ErrNotFound
	}

	id := str(track["id"])
	if id == "" {
		id = trackID
	}
	title := str(track["name"])
	if title == "" {
		title = deepFindString(track, []string{"trackName", "song_name", "title"})
	}

	names := make([]string, 0, 2)
	for _, item := range arr(track["artists"]) {
		artist := obj(item)
		name := str(artist["name"])
		if name == "" {
			name = str(dig(artist, "user_info", "nickname"))
		}
		if name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		if name := deepFindString(track, []string{"artistName", "singer", "author"}); name != "" {
			names = append(names, name)
		}
	}

	musicURL := qiShuiH5MusicURL(data)
	if musicURL == "" {
		return nil, ErrNoPlayURL
	}

	rawLyric := str(dig(data, "lyric", "content"))
	lyric, lyricLRC := qiShuiLyric(rawLyric)

	result := &Result{
		Source:   "qishui",
		SongID:   id,
		Title:    title,
		Singer:   strings.Join(names, "/"),
		Cover:    qiShuiH5Cover(track),
		Link:     qiShuiTrackPage + id,
		MusicURL: musicURL,
		Lyric:    lyric,
		LyricLRC: lyricLRC,
	}
	if result.Title == "" {
		result.Title = id
	}
	return result, nil
}

func qiShuiH5MusicURL(data map[string]interface{}) string {
	raw := dig(data, "track_player", "video_model")
	var model map[string]interface{}
	switch v := raw.(type) {
	case string:
		if v != "" {
			_ = json.Unmarshal([]byte(v), &model)
		}
	default:
		model = obj(raw)
	}
	for _, item := range arr(model["video_list"]) {
		video := obj(item)
		if u := str(video["main_url"]); u != "" {
			return u
		}
		if u := str(video["backup_url"]); u != "" {
			return u
		}
	}
	return ""
}

func qiShuiH5Cover(track map[string]interface{}) string {
	cover := obj(dig(track, "album", "url_cover"))
	if coverURLs := arr(cover["urls"]); len(coverURLs) > 0 {
		base := str(coverURLs[0])
		uri := str(cover["uri"])
		if base != "" && uri != "" {
			return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(uri, "/")
		}
	}
	for _, key := range []string{"cover_url", "coverURL", "url_cover"} {
		if value := str(track[key]); value != "" {
			return value
		}
	}
	return ""
}

// qiShuiLyric 把汽水 KRC 歌词转成纯文本和 LRC。
func qiShuiLyric(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if lyricTimeRe.MatchString(raw) {
		return cleanLyric(raw), raw
	}

	var plainLines []string
	var lrcLines []string
	for _, line := range strings.Split(raw, "\n") {
		m := krcLineRe.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) == 0 {
			continue
		}
		var text strings.Builder
		for _, token := range krcTokenRe.FindAllStringSubmatch(m[3], -1) {
			text.WriteString(token[4])
		}
		content := strings.TrimSpace(text.String())
		if content == "" {
			continue
		}
		plainLines = append(plainLines, content)
		var startMS int64
		_, _ = fmt.Sscanf(m[1], "%d", &startMS)
		lrcLines = append(lrcLines, fmt.Sprintf("[%02d:%02d.%03d]%s",
			startMS/60000, (startMS%60000)/1000, startMS%1000, content))
	}
	return strings.Join(plainLines, "\n"), strings.Join(lrcLines, "\n")
}

// qiShuiShareDetail 是分享页 SSR 兜底解析。
func qiShuiShareDetail(ctx context.Context, trackID, cookie string) (*Result, error) {
	headers := map[string]string{"Referer": "https://music.douyin.com/"}
	raw, err := doRequest(ctx, qiShuiTrackPage+url.QueryEscape(trackID),
		httpOptions{Cookie: cookie, Headers: headers})
	if err != nil {
		return nil, err
	}
	html := string(raw)
	// JSON 中 / 会被转义为 \/ 或 \u002F。
	text := strings.NewReplacer(`\/`, "/", `\u002F`, "/").Replace(html)

	res := &Result{
		Source:   "qishui",
		SongID:   trackID,
		Link:     qiShuiTrackPage + trackID,
		MusicURL: firstMatch(audioURLRe, text),
		Cover:    firstMatch(coverURLRe, text),
	}

	if data := extractSSRData(html); data != nil {
		res.Title = deepFindString(data, []string{"title", "trackName", "song_name", "track_name", "name"})
		res.Singer = deepFindString(data, []string{"artistName", "author", "artist_name", "singer", "artist"})

		rawLyric := deepFindString(data, []string{"lyric", "lyrics", "lrc"})
		res.Lyric, res.LyricLRC = qiShuiLyric(rawLyric)
	}

	if res.MusicURL == "" {
		return nil, ErrNoPlayURL
	}
	if res.Title == "" {
		res.Title = trackID
	}
	return res, nil
}

// ErrNoPlayURL 未能解析出播放地址。
var ErrNoPlayURL = &playURLError{}

type playURLError struct{}

func (*playURLError) Error() string { return "汽水音乐未解析出播放地址，页面结构可能已变更" }

// findTrackID 从搜索页 HTML 中提取 track_id。
func findTrackID(html string) string {
	text := strings.ReplaceAll(html, `\/`, "/")
	if m := qiShuiTrackIDRe.FindStringSubmatch(text); len(m) > 1 {
		return m[1]
	}
	return ""
}

func firstMatch(re *regexp.Regexp, text string) string {
	if m := re.FindString(text); m != "" {
		return m
	}
	return ""
}

// extractSSRData 提取页面内嵌的 SSR JSON。
func extractSSRData(html string) interface{} {
	candidates := make([]string, 0, 3)

	if m := qiShuiRenderRe.FindStringSubmatch(html); len(m) > 1 {
		raw := strings.TrimSpace(m[1])
		if decoded, err := url.QueryUnescape(raw); err == nil {
			candidates = append(candidates, decoded)
		}
		candidates = append(candidates, raw)
	}
	if m := qiShuiRouterRe.FindStringSubmatch(html); len(m) > 1 {
		candidates = append(candidates, strings.TrimSpace(m[1]))
	}

	for _, raw := range candidates {
		var data interface{}
		if err := json.Unmarshal([]byte(raw), &data); err == nil {
			return data
		}
	}
	return nil
}

// deepFindString 递归查找第一个匹配键名的非空字符串。
func deepFindString(v interface{}, keys []string) string {
	switch node := v.(type) {
	case map[string]interface{}:
		for _, key := range keys {
			if raw, ok := node[key]; ok {
				if s := str(raw); s != "" {
					return s
				}
			}
		}
		for _, child := range node {
			if s := deepFindString(child, keys); s != "" {
				return s
			}
		}
	case []interface{}:
		for _, child := range node {
			if s := deepFindString(child, keys); s != "" {
				return s
			}
		}
	}
	return ""
}
