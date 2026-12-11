package music

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// KuGou 酷狗音乐。
//
// 搜索走 songsearch.kugou.com；播放直链走网页端 r=play/getdata。
// 该接口强制要求 H5 签名（缺签名返回 err_code 20010），签名算法见 kgSignedQuery。
// 带会员 Cookie 时会返回付费歌曲的完整直链。
type KuGou struct{}

// kgSignSalt 酷狗 H5 接口签名盐（取自官方 infSign.min.js）。
const kgSignSalt = "NVPh5oo715z5DIWAeQlhMDsWXXQV4hwt"

// Source 实现 Searcher。
func (KuGou) Source() string { return "kugou" }

// Name 实现 Searcher。
func (KuGou) Name() string { return "酷狗音乐" }

// NeedCookie 实现 Searcher。匿名可搜到免费歌曲，付费歌曲需要登录 Cookie。
func (KuGou) NeedCookie() bool { return false }

// Search 实现 Searcher。
func (s KuGou) Search(ctx context.Context, keyword, singer, cookie string) (*Result, error) {
	cookie = withKgMid(cookie, randomHex())

	searchURL := "https://songsearch.kugou.com/song_search_v2?keyword=" + queryEscape(keyword) +
		"&page=1&pagesize=20&userid=-1&clientver=&platform=WebFilter&tag=em" +
		"&filter=2&iscorrection=1&privilege_filter=0"

	data, err := getJSON(ctx, searchURL, cookie, map[string]string{"Referer": "https://www.kugou.com/"})
	if err != nil {
		return nil, err
	}

	lists := arr(dig(data, "data", "lists"))
	if len(lists) == 0 {
		return nil, ErrNotFound
	}
	song := pickBestSong(lists, keyword, singer, func(m map[string]interface{}) string {
		return stripHTML(str(m["SongName"]))
	}, func(m map[string]interface{}) string {
		return str(m["SingerName"])
	})

	hash := str(song["FileHash"])
	albumID := str(song["AlbumID"])

	info := s.songInfo(ctx, hash, cookie)
	play := s.playData(ctx, hash, albumID, cookie)

	title := stripHTML(str(info["songName"]))
	if title == "" {
		title = stripHTML(str(song["SongName"]))
	}
	singers := str(info["author_name"])
	if singers == "" {
		singers = str(song["SingerName"])
	}

	// 直链优先取网页端接口（会员 Cookie 时可拿到付费歌曲），再回退移动端。
	musicURL := str(play["play_url"])
	if musicURL == "" {
		musicURL = str(play["play_backup_url"])
	}
	if musicURL == "" {
		musicURL = str(info["url"])
	}

	cover := str(play["img"])
	if cover == "" {
		cover = strings.ReplaceAll(str(info["album_img"]), "{size}", "500")
	}
	if cover == "" && albumID != "" {
		cover = "https://imge.kugou.com/stdmusic/500/" + albumID + ".jpg"
	}

	var durationMS int64
	if v, ok := play["timelength"].(float64); ok && v > 0 {
		durationMS = int64(v)
	} else if v, ok := info["timeLength"].(float64); ok && v > 0 {
		durationMS = int64(v)
	} else if v, ok := song["Duration"].(float64); ok {
		durationMS = int64(v) * 1000
	}

	rawLyric := s.lyric(ctx, hash, title, durationMS, cookie)

	note := ""
	if musicURL == "" {
		note = "酷狗未返回播放直链：该歌曲可能需要付费/会员权益，或 Cookie 登录态已失效"
	} else if v, ok := play["is_free_part"].(float64); ok && v == 1 {
		note = "酷狗仅返回了试听片段，完整播放需要会员 Cookie"
	}

	return &Result{
		Source:     s.Source(),
		SongID:     hash,
		Title:      title,
		Singer:     singers,
		Cover:      cover,
		Link:       "https://www.kugou.com/song/#hash=" + hash + "&album_id=" + albumID,
		MusicURL:   musicURL,
		Lyric:      cleanLyric(rawLyric),
		LyricLRC:   rawLyric,
		DurationMS: durationMS,
		Note:       note,
	}, nil
}

// songInfo 移动端歌曲信息接口（UTF-8，含歌名、歌手、封面）。
func (KuGou) songInfo(ctx context.Context, hash, cookie string) map[string]interface{} {
	reqURL := "https://m.kugou.com/app/i/getSongInfo.php?hash=" + queryEscape(hash) + "&cmd=playInfo"
	data, err := getJSON(ctx, reqURL, cookie, map[string]string{
		"Referer":    "https://m.kugou.com/",
		"User-Agent": "Mozilla/5.0 (iPhone; CPU iPhone OS 15_0 like Mac OS X) AppleWebKit/605.1.15",
	})
	if err != nil {
		return map[string]interface{}{}
	}
	return data
}

// playData 网页端播放接口，返回直链、封面、时长与限权字段。
//
// 接口要求 H5 签名，缺签名会返回 err_code 20010（参数错误）。
func (KuGou) playData(ctx context.Context, hash, albumID, cookie string) map[string]interface{} {
	params := map[string]string{
		"r":    "play/getdata",
		"hash": hash,
	}
	if albumID != "" {
		params["album_id"] = albumID
	}
	reqURL := "https://wwwapi.kugou.com/yy/index.php?" + kgSignedQuery(cookie, params)

	data, err := getJSON(ctx, reqURL, cookie, map[string]string{"Referer": "https://www.kugou.com/"})
	if err != nil {
		return map[string]interface{}{}
	}
	return obj(data["data"])
}

// kgSignedQuery 复刻酷狗 H5 签名（官方 infSign.min.js）：
//
//	signature = md5(salt + "k1=v1k2=v2..."（按 key 升序）+ salt)
//
// 公共参数为 srcappid/appid/clientver/clienttime/mid/uuid/dfid/platid/userid/token，
// 其中 mid、dfid、userid、token 从登录 Cookie 中取，缺失时用随机值与匿名值兜底。
func kgSignedQuery(cookie string, params map[string]string) string {
	mid := cookieValue(cookie, "kg_mid")
	if mid == "" {
		mid = randomHex()
	}
	dfid := cookieValue(cookie, "kg_dfid")
	if dfid == "" {
		dfid = "-"
	}
	userID := cookieValue(cookie, "KugooID")
	if userID == "" {
		userID = "0"
	}

	all := map[string]string{
		"srcappid":   "2919",
		"appid":      "1014",
		"clientver":  "20000",
		"clienttime": strconv.FormatInt(time.Now().UnixMilli(), 10),
		"mid":        mid,
		"uuid":       mid,
		"dfid":       dfid,
		"platid":     "4",
		"userid":     userID,
		"token":      cookieValue(cookie, "t"),
	}
	for k, v := range params {
		all[k] = v
	}

	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var sb strings.Builder
	for _, k := range keys {
		sb.WriteString(k + "=" + all[k])
	}
	all["signature"] = fmt.Sprintf("%x", md5.Sum([]byte(kgSignSalt+sb.String()+kgSignSalt)))

	query := url.Values{}
	for k, v := range all {
		query.Set(k, v)
	}
	return query.Encode()
}

// lyric 从酷狗歌词库获取歌词（返回 LRC 文本）。
func (KuGou) lyric(ctx context.Context, hash, title string, durationMS int64, cookie string) string {
	searchURL := fmt.Sprintf(
		"https://lyrics.kugou.com/search?ver=1&man=yes&client=pc&keyword=%s&duration=%d&hash=%s",
		queryEscape(title), durationMS, queryEscape(hash))

	data, err := getJSON(ctx, searchURL, cookie, nil)
	if err != nil {
		return ""
	}
	candidates := arr(data["candidates"])
	if len(candidates) == 0 {
		return ""
	}

	item := obj(candidates[0])
	downURL := fmt.Sprintf(
		"https://lyrics.kugou.com/download?ver=1&client=pc&id=%s&accesskey=%s&fmt=lrc&charset=utf8",
		str(item["id"]), queryEscape(str(item["accesskey"])))

	downData, err := getJSON(ctx, downURL, cookie, nil)
	if err != nil {
		return ""
	}
	content := str(downData["content"])
	if content == "" {
		return ""
	}

	decoded, err := base64.StdEncoding.DecodeString(content)
	if err != nil {
		return ""
	}
	return string(decoded)
}

// withKgMid 追加 kg_mid，规避酷狗错误码 20010。
func withKgMid(cookie, mid string) string {
	cookie = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(cookie), ";"))
	if cookie == "" {
		return "kg_mid=" + mid
	}
	if strings.Contains(cookie, "kg_mid=") {
		return cookie
	}
	return cookie + "; kg_mid=" + mid
}

// randomHex 生成 32 位随机串作设备标识。
func randomHex() string {
	seed := fmt.Sprintf("%d-%d", time.Now().UnixNano(), strconv.IntSize)
	sum := md5.Sum([]byte(seed))
	return fmt.Sprintf("%x", sum)
}
