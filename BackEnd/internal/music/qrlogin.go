package music

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// QRSessionInfo 扫码登录会话给前端的展示信息。
type QRSessionInfo struct {
	Key       string // 上游二维码 key / qrsig，轮询时使用
	Image     string // data:image/...;base64,...，为空时前端用 QRURL 渲染
	QRURL     string // 需前端渲染二维码的链接
	Cookie    string // 网易云扫码会话 Cookie（jar），轮询时需带上
	ExpiresIn int    // 秒
}

const (
	ptHost        = "https://ssl.ptlogin2.qq.com"
	ptReferer     = "https://xui.ptlogin2.qq.com/"
	qqConnectApp  = "100497308" // y.qq.com 的 QQ 互联 appid
	qqWXApp       = "wx48db31d50e334801"
	graphOAuthURL = "https://graph.qq.com/oauth2.0/authorize"
)

// QQQRStart 申请 QQ 登录二维码，返回 qrsig 与 PNG 图片。
func QQQRStart(ctx context.Context) (*QRSessionInfo, error) {
	q := url.Values{
		"appid":       {"716027609"},
		"daid":        {"383"},
		"pt_3rd_aid":  {qqConnectApp},
		"d":           {"72"},
		"e":           {"2"},
		"l":           {"M"},
		"s":           {"3"},
		"v":           {"4"},
		"t":           {strconv.FormatFloat(rand.Float64(), 'f', 12, 64)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ptHost+"/ptqrshow?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", ptReferer)

	resp, err := httpNoRedirect.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("申请 QQ 二维码失败：HTTP %d", resp.StatusCode)
	}
	qrsig := ""
	for _, c := range resp.Cookies() {
		if c.Name == "qrsig" {
			qrsig = c.Value
		}
	}
	if qrsig == "" {
		return nil, fmt.Errorf("申请 QQ 二维码失败：未获取到 qrsig")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return &QRSessionInfo{
		Key:       qrsig,
		Image:     "data:image/png;base64," + base64.StdEncoding.EncodeToString(body),
		ExpiresIn: 180,
	}, nil
}

// QQQRCheck 轮询 QQ 扫码状态。status 取值：waiting / scanned / confirmed / expired / refused。
func QQQRCheck(ctx context.Context, qrsig string) (status, cookie string, err error) {
	q := url.Values{
		"from_ui":      {"1"},
		"g":            {"1"},
		"h":            {"1"},
		"has_onekey":   {"1"},
		"js_type":      {"1"},
		"js_ver":       {"20102616"},
		"pt_uistyle":   {"40"},
		"ptlang":       {"2052"},
		"ptredirect":   {"0"},
		"t":            {"1"},
		"u1":           {"https://graph.qq.com/oauth2.0/login_jump"},
		"appid":        {"716027609"},
		"daid":         {"383"},
		"pt_3rd_aid":   {qqConnectApp},
		"ptqrtoken":    {strconv.FormatUint(uint64(qqHash33Seed0(qrsig)), 10)},
		"action":       {"0-0-" + strconv.FormatInt(time.Now().UnixMilli(), 10)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ptHost+"/ptqrlogin?"+q.Encode(), nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", ptReferer)
	req.Header.Set("Cookie", "qrsig="+qrsig)

	resp, err := httpNoRedirect.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", err
	}
	args := parsePTUICB(string(body))
	if len(args) == 0 {
		return "waiting", "", nil
	}
	switch args[0] {
	case "0":
		if len(args) < 3 {
			return "", "", fmt.Errorf("QQ 扫码登录未返回回调地址")
		}
		c, err := qqFinishLogin(ctx, args[2])
		return "confirmed", c, err
	case "65":
		return "expired", "", nil
	case "67":
		return "scanned", "", nil
	case "68":
		return "refused", "", nil
	default:
		return "waiting", "", nil
	}
}

func qqHash33Seed0(s string) uint32 {
	var h uint32
	for i := 0; i < len(s); i++ {
		h = ((h << 5) + h) + uint32(s[i])
	}
	return h & 0x7fffffff
}

// parsePTUICB 解析 ptuiCB('0','0','https://...',...) 中的引号参数。
func parsePTUICB(text string) []string {
	start := strings.Index(text, "ptuiCB(")
	if start < 0 {
		return nil
	}
	args := make([]string, 0, 5)
	cur := ""
	inQuote := false
	escaped := false
	for _, r := range text[start+len("ptuiCB("):] {
		if !inQuote {
			if r == '\'' {
				inQuote = true
				cur = ""
			} else if r == ')' {
				break
			}
			continue
		}
		if escaped {
			cur += string(r)
			escaped = false
		} else if r == '\\' {
			escaped = true
		} else if r == '\'' {
			args = append(args, cur)
			inQuote = false
		} else {
			cur += string(r)
		}
	}
	return args
}

func qqFinishLogin(ctx context.Context, checkSigURL string) (string, error) {
	// 访问回调地址，让 ptlogin 下发 p_skey
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checkSigURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", ptReferer)
	resp, err := httpNoRedirect.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	jar := mergeSetCookies("", resp.Header.Values("Set-Cookie"))
	pSkey := cookieValue(jar, "p_skey")
	if pSkey == "" {
		return "", fmt.Errorf("QQ 登录未完成：未获取到 p_skey")
	}

	form := url.Values{
		"client_id":     {qqConnectApp},
		"redirect_uri":  {"https://y.qq.com/portal/wx_redirect.html?login_type=1&surl=https://y.qq.com/"},
		"response_type": {"code"},
		"state":         {"state"},
		"scope":         {"get_user_info,get_app_friends"},
		"openapi":       {"1010_1030"},
		"switch":        {""},
		"from_ptlogin":  {"1"},
		"src":           {"1"},
		"update_auth":   {"1"},
		"ui":            {strconv.FormatInt(time.Now().UnixNano(), 10)},
		"g_tk":          {strconv.FormatUint(uint64(qqMusicGTK(pSkey)), 10)},
		"auth_time":     {strconv.FormatInt(time.Now().UnixMilli(), 10)},
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, graphOAuthURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", ptReferer)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err = httpNoRedirect.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	loc, _ := url.Parse(resp.Header.Get("Location"))
	code := loc.Query().Get("code")
	if code == "" {
		return "", fmt.Errorf("QQ 授权未完成：未返回 code")
	}

	payload := map[string]interface{}{
		"comm": map[string]interface{}{
			"uin":          "0",
			"format":       "json",
			"ct":           24,
			"cv":           0,
			"tmeLoginType": 2,
		},
		"req": map[string]interface{}{
			"module": "QQConnectLogin.LoginServer",
			"method": "QQLogin",
			"param":  map[string]interface{}{"code": code},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	data, err := doRequest(ctx, "https://u.y.qq.com/cgi-bin/musicu.fcg", httpOptions{
		Method: http.MethodPost,
		Body:   string(escapeJSONNonASCII(raw)),
		Headers: map[string]string{
			"Content-Type": "application/json",
			"Referer":      "https://y.qq.com/",
			"Origin":       "https://y.qq.com",
		},
	})
	if err != nil {
		return "", err
	}
	out, err := parseJSON(data)
	if err != nil {
		return "", err
	}
	if c := str(dig(out, "req", "code")); c != "" && c != "0" {
		return "", fmt.Errorf("QQ 音乐登录失败（code %s）", c)
	}
	info := obj(dig(out, "req", "data"))
	key := str(info["musickey"])
	uin := stripQQPrefix(firstNonEmpty(str(info["str_musicid"]), str(info["musicid"])))
	if key == "" || uin == "" {
		return "", fmt.Errorf("QQ 音乐登录失败：未返回 musickey / musicid")
	}

	cookie := "uin=" + uin + "; qm_keyst=" + key + "; qqmusic_key=" + key +
		"; pgv_pvid=" + strconv.FormatInt(rand.Int63n(8999999999)+1000000000, 10) +
		"; tmeLoginType=2; login_type=1"
	cookie = setCookieIfNotEmpty(cookie, "qm_refresh_key", str(info["refresh_key"]))
	cookie = setCookieIfNotEmpty(cookie, "psrf_qqopenid", str(info["openid"]))
	cookie = setCookieIfNotEmpty(cookie, "psrf_qqunionid", str(info["unionid"]))
	cookie = setCookieIfNotEmpty(cookie, "psrf_qqrefresh_token", str(info["refresh_token"]))
	cookie = setCookieIfNotEmpty(cookie, "psrf_qqaccess_token", str(info["access_token"]))
	cookie = setCookieIfNotEmpty(cookie, "euin", str(info["encryptUin"]))
	if v := parseFlexInt(str(info["expired_at"])); v > 0 {
		cookie = setCookieValue(cookie, "psrf_access_token_expiresAt", strconv.FormatInt(v, 10))
	}
	if v := parseFlexInt(str(info["musickeyCreateTime"])); v > 0 {
		cookie = setCookieValue(cookie, "psrf_musickey_createtime", strconv.FormatInt(v, 10))
	}
	return cookie, nil
}

// ---------------------------------------------------------------- 网易云扫码登录

const neteaseQRCookie = "os=pc; appver=2.10.13"

// NetEaseQRStart 获取网易云二维码 unikey，前端使用 qrcode.vue 渲染 QRURL。
// weapi 网页扫码流程使用 type=1；type=3 属于 eapi 客户端流程，与 weapi 混用会导致确认后无法登录。
func NetEaseQRStart(ctx context.Context) (*QRSessionInfo, error) {
	form, err := neteaseWeAPIForm(`{"type":1,"noCheckToken":"true","csrf_token":""}`)
	if err != nil {
		return nil, err
	}
	data, headers, err := doRequestWithHeaders(ctx, "https://music.163.com/weapi/login/qrcode/unikey", httpOptions{
		Method: http.MethodPost,
		Body:   form.Encode(),
		Cookie: neteaseQRCookie,
		Headers: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Referer":      "https://music.163.com/",
			"Origin":       "https://music.163.com",
		},
	})
	if err != nil {
		return nil, err
	}
	jar := mergeSetCookies(neteaseQRCookie, headers.Values("Set-Cookie"))
	out, err := parseJSON(data)
	if err != nil {
		return nil, err
	}
	key := str(dig(out, "data", "unikey"))
	if key == "" {
		key = str(out["unikey"])
	}
	if key == "" {
		return nil, fmt.Errorf("网易云未返回二维码 key（code %s）", str(out["code"]))
	}
	return &QRSessionInfo{
		Key:       key,
		QRURL:     "https://music.163.com/login?codekey=" + url.QueryEscape(key),
		Cookie:    jar,
		ExpiresIn: 300,
	}, nil
}

// NetEaseQRCheck 轮询网易云扫码状态：waiting / scanned / confirmed / expired。
// jar 为会话累积的 Cookie，需跨轮询保持一致，否则上游无法把确认结果与本次二维码关联。
func NetEaseQRCheck(ctx context.Context, key, jar string) (status, cookie, nextJar string, err error) {
	if jar == "" {
		jar = neteaseQRCookie
	}
	csrf := cookieValue(jar, "__csrf")
	payload := fmt.Sprintf(`{"key":%q,"type":1,"noCheckToken":"true","csrf_token":%q}`, key, csrf)
	form, err := neteaseWeAPIForm(payload)
	if err != nil {
		return "", "", jar, err
	}
	data, headers, err := doRequestWithHeaders(ctx, "https://music.163.com/weapi/login/qrcode/client/login", httpOptions{
		Method: http.MethodPost,
		Body:   form.Encode(),
		Cookie: jar,
		Headers: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Referer":      "https://music.163.com/",
			"Origin":       "https://music.163.com",
		},
	})
	if err != nil {
		return "", "", jar, err
	}
	nextJar = mergeSetCookies(jar, headers.Values("Set-Cookie"))
	out, err := parseJSON(data)
	if err != nil {
		return "", "", nextJar, err
	}
	switch str(out["code"]) {
	case "803":
		c := mergeSetCookies(nextJar, headers.Values("Set-Cookie"))
		if cookieValue(c, "MUSIC_U") == "" {
			return "", "", nextJar, fmt.Errorf("网易云扫码成功但未返回 MUSIC_U")
		}
		return "confirmed", c, nextJar, nil
	case "802":
		return "scanned", "", nextJar, nil
	case "800":
		return "expired", "", nextJar, nil
	case "801":
		return "waiting", "", nextJar, nil
	default:
		msg := str(out["message"])
		if msg == "" {
			msg = str(out["msg"])
		}
		if msg == "" {
			msg = "未知状态"
		}
		return "", "", nextJar, fmt.Errorf("网易云扫码状态异常（code %s：%s）", str(out["code"]), msg)
	}
}
