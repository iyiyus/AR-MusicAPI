package music

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// QQMusic QQ 音乐。
type QQMusic struct{}

// Source 实现 Searcher。
func (QQMusic) Source() string { return "qqmusic" }

// Name 实现 Searcher。
func (QQMusic) Name() string { return "QQ音乐" }

// NeedCookie 实现 Searcher。搜索接口需要登录 Cookie（uin + qqmusic_key）。
func (QQMusic) NeedCookie() bool { return true }

// Search 实现 Searcher。
func (s QQMusic) Search(ctx context.Context, keyword, singer, cookie string) (*Result, error) {
	list, err := s.search(ctx, keyword, cookie)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	song := pickBestSong(list, keyword, singer, func(m map[string]interface{}) string {
		if name := str(m["name"]); name != "" {
			return name
		}
		return str(m["title"])
	}, func(m map[string]interface{}) string {
		return joinSingers(arr(m["singer"]), "name")
	})

	songmid := str(song["mid"])
	if songmid == "" {
		songmid = str(song["songmid"])
	}
	albummid := str(song["albummid"])
	if albummid == "" {
		if album := obj(song["album"]); album != nil {
			albummid = str(album["mid"])
		}
	}
	title := str(song["name"])
	if title == "" {
		title = str(song["title"])
	}
	singers := joinSingers(arr(song["singer"]), "name")

	musicURL := s.vkey(ctx, songmid, cookie)

	var durationMS int64
	if v, ok := song["interval"].(float64); ok && v > 0 {
		durationMS = int64(v) * 1000
	}

	rawLyric := s.lyric(ctx, songmid, cookie)

	note := ""
	if musicURL == "" {
		note = "QQ音乐未返回播放直链：请检查 Cookie 是否包含 qqmusic_key / qm_keyst，" +
			"以及账号是否具备对应音质权益。封面/歌词/详情页仍可正常使用。"
	}

	// 没有专辑 mid 时不拼地址，避免返回 404 的封面
	cover := ""
	if albummid != "" {
		cover = "https://y.gtimg.cn/music/photo_new/T002R300x300M000" + albummid + ".jpg"
	}

	songID := str(song["id"])
	if songID == "" {
		songID = str(song["songid"])
	}

	return &Result{
		Source:     s.Source(),
		SongID:     songID,
		Title:      title,
		Singer:     singers,
		Cover:      cover,
		Link:       "https://y.qq.com/n/ryqq/songDetail/" + songmid,
		MusicURL:   musicURL,
		Lyric:      cleanLyric(rawLyric),
		LyricLRC:   rawLyric,
		DurationMS: durationMS,
		Note:       note,
	}, nil
}

// search 调 musicu.fcg 搜索歌曲。
//
// 旧的 c.y.qq.com/soso/fcgi-bin/client_search_cp 已停止服务（返回 HTTP 500），
// 网页端现走 musicu.fcg 的 music.search.SearchCgiService 模块。
// 注意：请求体中的中文必须转成 \uXXXX，否则上游返回的歌名会变成替换字符。
func (QQMusic) search(ctx context.Context, keyword, cookie string) ([]interface{}, error) {
	uin := cookieValue(cookie, "uin")
	if strings.TrimSpace(cookie) == "" || uin == "" {
		return nil, fmt.Errorf("QQ音乐搜索需要登录 Cookie（需包含 uin 与 qqmusic_key）")
	}

	payload := map[string]interface{}{
		"comm": map[string]interface{}{
			"uin":    uin,
			"format": "json",
			"ct":     24,
			"cv":     0,
		},
		"req": map[string]interface{}{
			"module": "music.search.SearchCgiService",
			"method": "DoSearchForQQMusicDesktop",
			"param": map[string]interface{}{
				"grp":          1,
				"num_per_page": 20,
				"page_num":     1,
				"query":        keyword,
				"search_type":  0,
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	data, err := doRequest(ctx, "https://u.y.qq.com/cgi-bin/musicu.fcg", httpOptions{
		Method: http.MethodPost,
		Body:   string(escapeJSONNonASCII(raw)),
		Cookie: cookie,
		Headers: map[string]string{
			"Content-Type": "application/json",
			"Referer":      "https://y.qq.com/",
			"Origin":       "https://y.qq.com",
		},
	})
	if err != nil {
		return nil, err
	}
	out, err := parseJSON(data)
	if err != nil {
		return nil, err
	}
	if code := str(dig(out, "req", "code")); code != "" && code != "0" {
		return nil, fmt.Errorf("QQ音乐搜索失败（code %s），请检查 Cookie 是否有效", code)
	}
	return arr(dig(out, "req", "data", "body", "song", "list")), nil
}

// escapeJSONNonASCII 把 JSON 中的非 ASCII 字符转成 \uXXXX。
// Go 的 encoding/json 默认输出 UTF-8 原文，QQ 音乐接口会因此把中文识别成乱码。
func escapeJSONNonASCII(raw []byte) []byte {
	var sb strings.Builder
	sb.Grow(len(raw) + 16)
	for _, r := range string(raw) {
		switch {
		case r < 0x80:
			sb.WriteByte(byte(r))
		case r > 0xFFFF:
			r -= 0x10000
			fmt.Fprintf(&sb, `\u%04x\u%04x`, 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		default:
			fmt.Fprintf(&sb, `\u%04x`, r)
		}
	}
	return []byte(sb.String())
}

// vkey 获取播放地址。
//
// uin 必须与 Cookie 中的 uin 一致，否则接口只会返回空 purl。
func (QQMusic) vkey(ctx context.Context, songmid, cookie string) string {
	guid := cookieValue(cookie, "pgv_pvid")
	if guid == "" {
		guid = strconv.FormatInt(int64(rand.Int63n(8999999999)+1000000000), 10)
	}

	uin := cookieValue(cookie, "uin")
	if uin == "" {
		uin = "0"
	}

	payload := map[string]interface{}{
		"comm": map[string]interface{}{
			"uin":    uin,
			"format": "json",
			"ct":     24,
			"cv":     0,
		},
		"req_0": map[string]interface{}{
			"module": "vkey.GetVkeyServer",
			"method": "CgiGetVkey",
			"param": map[string]interface{}{
				"guid":      guid,
				"songmid":   []string{songmid},
				"songtype":  []int{0},
				"uin":       uin,
				"loginflag": 1,
				"platform":  "20",
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}

	// 网页端 vkey 接口需要 g_tk，否则登录态不会被识别，会员歌曲会返回 result=104003。
	reqValues := url.Values{}
	reqValues.Set("data", string(raw))
	if skey := cookieValue(cookie, "qqmusic_key"); skey != "" {
		reqValues.Set("g_tk", strconv.FormatUint(uint64(qqMusicGTK(skey)), 10))
	} else if skey = cookieValue(cookie, "qm_keyst"); skey != "" {
		reqValues.Set("g_tk", strconv.FormatUint(uint64(qqMusicGTK(skey)), 10))
	}

	reqURL := "https://u.y.qq.com/cgi-bin/musicu.fcg?" + reqValues.Encode()
	data, err := getJSON(ctx, reqURL, cookie, map[string]string{"Referer": "https://y.qq.com/"})
	if err != nil {
		return ""
	}

	infoList := arr(dig(data, "req_0", "data", "midurlinfo"))
	if len(infoList) == 0 {
		return ""
	}
	purl := str(dig(infoList[0], "purl"))
	if purl == "" {
		return ""
	}

	sipList := arr(dig(data, "req_0", "data", "sip"))
	sip := "https://ws.stream.qqmusic.qq.com/"
	if len(sipList) > 0 {
		if v := str(sipList[0]); v != "" {
			sip = v
		}
	}
	return sip + purl
}

// qqMusicGTK 按 QQ 音乐网页端算法从 skey/qqmusic_key 计算 g_tk。
func qqMusicGTK(skey string) uint32 {
	var hash uint32 = 5381
	for i := 0; i < len(skey); i++ {
		hash = ((hash << 5) + hash) + uint32(skey[i])
	}
	return hash & 0x7fffffff
}

// lyric 获取歌词。
func (QQMusic) lyric(ctx context.Context, songmid, cookie string) string {
	reqURL := fmt.Sprintf(
		"https://c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg?songmid=%s&format=json&nobase64=1",
		queryEscape(songmid))
	data, err := getJSON(ctx, reqURL, cookie, map[string]string{"Referer": "https://y.qq.com/"})
	if err != nil {
		return ""
	}
	return str(data["lyric"])
}
