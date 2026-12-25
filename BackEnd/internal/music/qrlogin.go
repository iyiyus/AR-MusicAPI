package music

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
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
		"appid":      {"716027609"},
		"daid":       {"383"},
		"pt_3rd_aid": {qqConnectApp},
		"d":          {"72"},
		"e":          {"2"},
		"l":          {"M"},
		"s":          {"3"},
		"v":          {"4"},
		"t":          {strconv.FormatFloat(rand.Float64(), 'f', 12, 64)},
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
		"from_ui":    {"1"},
		"g":          {"1"},
		"h":          {"1"},
		"has_onekey": {"1"},
		"js_type":    {"1"},
		"js_ver":     {"20102616"},
		"pt_uistyle": {"40"},
		"ptlang":     {"2052"},
		"ptredirect": {"0"},
		"t":          {"1"},
		"u1":         {"https://graph.qq.com/oauth2.0/login_jump"},
		"aid":        {"716027609"},
		"daid":       {"383"},
		"pt_3rd_aid": {qqConnectApp},
		"ptqrtoken":  {strconv.FormatUint(uint64(qqHash33Seed0(qrsig)), 10)},
		"action":     {"0-0-" + strconv.FormatInt(time.Now().UnixMilli(), 10)},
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
		u, err := url.Parse(args[2])
		if err != nil {
			return "", "", fmt.Errorf("QQ 扫码登录回调地址无效：%w", err)
		}
		q := u.Query()
		uin, sigx := q.Get("uin"), q.Get("ptsigx")
		qqLog("ptqrlogin ok: host=%s ptsigx=%t uin=%t params=%s", u.Host,
			sigx != "", uin != "", qqRedact(args[2]))
		if uin == "" || sigx == "" {
			return "", "", fmt.Errorf("QQ 扫码登录回调缺少 uin / ptsigx")
		}
		c, err := qqFinishLogin(ctx, uin, sigx)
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

// httpQRRedirect 跟随 OAuth 授权跳转链，最终回调 URL 中带 code。
var httpQRRedirect = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(_ *http.Request, via []*http.Request) error {
		if len(via) >= 6 {
			return fmt.Errorf("QQ 授权跳转次数过多")
		}
		return nil
	},
}

func finalURL(resp *http.Response) string {
	if resp == nil || resp.Request == nil || resp.Request.URL == nil {
		return ""
	}
	return resp.Request.URL.String()
}

var qqSecretRe = regexp.MustCompile(`(?i)\b(code|ptsigx|p_skey|skey|musickey|refresh_key|access_token|refresh_token|auth_time)=([^&'"\s]+)`)

// qqRedact 脱敏并截断上游响应，便于排查扫码登录问题而不泄露票据。
func qqRedact(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	s = qqSecretRe.ReplaceAllString(s, "$1=<redacted>")
	if len(s) > 360 {
		s = s[:360] + "..."
	}
	return s
}

func qqCookieNames(values []string) string {
	names := make([]string, 0, len(values))
	for _, v := range values {
		if p := strings.SplitN(v, ";", 2)[0]; p != "" {
			if kv := strings.SplitN(p, "=", 2); len(kv) == 2 {
				names = append(names, kv[0])
			}
		}
	}
	return strings.Join(names, ",")
}

func qqLog(format string, args ...interface{}) {
	log.Printf("[qq-qr] "+format, args...)
}

type qqSetCookie struct {
	Name   string
	Value  string
	Domain string
	Path   string
}

func parseQQSetCookies(values []string) []qqSetCookie {
	out := make([]qqSetCookie, 0, len(values))
	for _, h := range values {
		parts := strings.Split(h, ";")
		if len(parts) == 0 {
			continue
		}
		kv := strings.SplitN(strings.TrimSpace(parts[0]), "=", 2)
		if len(kv) != 2 || kv[0] == "" || strings.TrimSpace(kv[1]) == "" {
			continue // 空值代表删除 Cookie
		}
		c := qqSetCookie{Name: strings.TrimSpace(kv[0]), Value: strings.TrimSpace(kv[1]), Path: "/"}
		for _, attr := range parts[1:] {
			a := strings.SplitN(strings.TrimSpace(attr), "=", 2)
			switch strings.ToLower(strings.TrimSpace(a[0])) {
			case "domain":
				if len(a) == 2 {
					c.Domain = strings.ToLower(strings.TrimSpace(a[1]))
				}
			case "path":
				if len(a) == 2 {
					c.Path = strings.TrimSpace(a[1])
				}
			}
		}
		out = append(out, c)
	}
	return out
}

// hostMatches 判断 Cookie 的 Domain 是否会被浏览器发送到指定主机。
func (c qqSetCookie) hostMatches(host string) bool {
	d := strings.TrimPrefix(strings.ToLower(c.Domain), ".")
	if d == "" {
		return true
	}
	return host == d || strings.HasSuffix(host, "."+d)
}

func qqCookieForHost(cookies []qqSetCookie, name, host string) string {
	val := ""
	bestScore := 0
	for _, c := range cookies {
		if !strings.EqualFold(c.Name, name) || !c.hostMatches(host) {
			continue
		}
		score := 1
		d := strings.TrimPrefix(strings.ToLower(c.Domain), ".")
		if d == host {
			score = 2 // 精确匹配优先于父域 .qq.com
		}
		if score >= bestScore && c.Value != "" {
			val = c.Value
			bestScore = score
		}
	}
	return val
}

func qqCookieValue(cookies []qqSetCookie, name string) string {
	val := ""
	for _, c := range cookies {
		if strings.EqualFold(c.Name, name) {
			val = c.Value
		}
	}
	return val
}

func containsString(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func qqMask(v string) string {
	if len(v) <= 6 {
		return fmt.Sprintf("*** (len=%d)", len(v))
	}
	return v[:3] + "***" + v[len(v)-3:] + fmt.Sprintf(" (len=%d)", len(v))
}

func qqAuthorizeOnce(ctx context.Context, cookie string) (code string, status int, detail string, err error) {
	pSkey := cookieValue(cookie, "p_skey")
	form := url.Values{
		"response_type": {"code"},
		"client_id":     {qqConnectApp},
		"redirect_uri":  {"https://y.qq.com/portal/wx_redirect.html?login_type=1&surl=https://y.qq.com/"},
		"scope":         {"get_user_info,get_app_friends"},
		"state":         {"state"},
		"switch":        {""},
		"from_ptlogin":  {"1"},
		"src":           {"1"},
		"update_auth":   {"1"},
		"openapi":       {"1010_1030"},
		"g_tk":          {strconv.FormatUint(uint64(qqMusicGTK(pSkey)), 10)},
		"auth_time":     {strconv.FormatInt(time.Now().UnixMilli(), 10)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, graphOAuthURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, "", err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", ptReferer)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", cookie)
	resp, err := httpNoRedirect.Do(req)
	if err != nil {
		return "", 0, "", err
	}
	defer resp.Body.Close()
	status = resp.StatusCode
	loc := resp.Header.Get("Location")
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if u, perr := url.Parse(loc); perr == nil && u.Query().Get("code") != "" {
		return u.Query().Get("code"), status, "location has code", nil
	}
	detail = fmt.Sprintf("http=%d location=%s body=%s", status, qqRedact(loc), qqRedact(string(body)))
	if status < 300 || status >= 400 || loc == "" {
		return "", status, detail, nil
	}
	if strings.Contains(loc, "which=Login") || strings.Contains(loc, "/oauth2.0/show") {
		return "", status, detail + " (redirected to login page)", nil
	}
	next, perr := url.Parse(loc)
	if perr != nil {
		return "", status, detail, nil
	}
	if next.Scheme == "" {
		next.Scheme = "https"
		if base, berr := url.Parse(graphOAuthURL); berr == nil && next.Host == "" {
			next.Host = base.Host
		}
	}
	freq, ferr := http.NewRequestWithContext(ctx, http.MethodGet, next.String(), nil)
	if ferr != nil {
		return "", status, detail, nil
	}
	freq.Header.Set("User-Agent", defaultUA)
	freq.Header.Set("Referer", ptReferer)
	freq.Header.Set("Cookie", cookie)
	fresp, ferr := httpQRRedirect.Do(freq)
	if ferr != nil || fresp == nil {
		return "", status, detail, nil
	}
	defer fresp.Body.Close()
	if fresp.Request != nil && fresp.Request.URL != nil {
		if c := fresp.Request.URL.Query().Get("code"); c != "" {
			return c, fresp.StatusCode, "redirect chain has code", nil
		}
	}
	fb, _ := io.ReadAll(io.LimitReader(fresp.Body, 1024))
	return "", fresp.StatusCode, fmt.Sprintf("followed http=%d final=%s body=%s",
		fresp.StatusCode, qqRedact(finalURL(fresp)), qqRedact(string(fb))), nil
}

func qqAuthorizeCode(ctx context.Context, cookies []qqSetCookie, uinCandidates, skeyCandidates []string) (string, error) {
	pUin := qqCookieForHost(cookies, "p_uin", "graph.qq.com")
	pt4 := qqCookieForHost(cookies, "pt4_token", "graph.qq.com")
	ptOAuth := qqCookieForHost(cookies, "pt_oauth_token", "graph.qq.com")
	pt2g := qqCookieForHost(cookies, "pt2gguin", "graph.qq.com")

	type attempt struct {
		desc   string
		cookie string
	}
	attempts := make([]attempt, 0, 8)
	seen := map[string]bool{}
	add := func(desc, cookie string) {
		if cookie == "" || seen[cookie] {
			return
		}
		seen[cookie] = true
		attempts = append(attempts, attempt{desc, cookie})
	}
	for _, sk := range skeyCandidates {
		// 实测 graph.qq.com 需要完整的登录态 Cookie：uin 必须是带 o 前缀的 p_uin，并带上 pt4_token / pt_oauth_token
		if pUin != "" && pt4 != "" {
			ck := "uin=" + pUin + "; p_skey=" + sk + "; p_uin=" + pUin + "; pt4_token=" + pt4
			if ptOAuth != "" {
				ck += "; pt_oauth_token=" + ptOAuth
			}
			if pt2g != "" {
				ck += "; pt2gguin=" + pt2g
			}
			add("graph.qq.com cookies (p_uin + tokens)", ck)
		}
		for _, u := range uinCandidates {
			add("uin="+qqMask(u)+" p_skey="+qqMask(sk), "uin="+u+"; p_skey="+sk)
		}
	}

	lastErr := fmt.Errorf("QQ 授权未完成：未返回 code")
	for i, a := range attempts {
		code, status, detail, err := qqAuthorizeOnce(ctx, a.cookie)
		qqLog("authorize attempt %d/%d (%s): code=%t %s", i+1, len(attempts), a.desc, code != "", detail)
		if err != nil {
			lastErr = fmt.Errorf("QQ 授权请求失败：%w", err)
			continue
		}
		if code != "" {
			return code, nil
		}
		lastErr = fmt.Errorf("QQ 授权未完成：未返回 code（HTTP %d）", status)
	}
	return "", lastErr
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

func qqFinishLogin(ctx context.Context, uin, sigx string) (string, error) {
	// 用 ptsigx 换取 p_skey（check_sig 由 ptlogin 下发登录票据）
	q := url.Values{
		"uin":            {uin},
		"pttype":         {"1"},
		"service":        {"ptqrlogin"},
		"nodirect":       {"0"},
		"ptsigx":         {sigx},
		"s_url":          {"https://graph.qq.com/oauth2.0/login_jump"},
		"ptlang":         {"2052"},
		"ptredirect":     {"100"},
		"aid":            {"716027609"},
		"daid":           {"383"},
		"j_later":        {"0"},
		"low_login_hour": {"0"},
		"regmaster":      {"0"},
		"pt_login_type":  {"3"},
		"pt_aid":         {"0"},
		"pt_aaid":        {"16"},
		"pt_light":       {"0"},
		"pt_3rd_aid":     {qqConnectApp},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://ssl.ptlogin2.graph.qq.com/check_sig?"+q.Encode(), nil)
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
	cookies := parseQQSetCookies(resp.Header.Values("Set-Cookie"))
	// 不同作用域的 Cookie 不能混用：发送给 graph.qq.com 的必须是 graph.qq.com / .qq.com 作用域
	pSkey := qqCookieForHost(cookies, "p_skey", "graph.qq.com")
	pUin := qqCookieForHost(cookies, "p_uin", "graph.qq.com")
	pSkeyAlt := qqCookieValue(cookies, "p_skey")
	qqLog("check_sig: http=%d cookies=%s p_skey=%t p_skey_alt=%t p_uin=%t", resp.StatusCode,
		qqCookieNames(resp.Header.Values("Set-Cookie")), pSkey != "", pSkeyAlt != "", pUin != "")
	if pSkey == "" && pSkeyAlt == "" {
		return "", fmt.Errorf("QQ 登录未完成：未获取到 p_skey")
	}

	// 必须携带登录态 Cookie（uin + p_skey），否则 graph.qq.com 不会签发授权 code
	uinCandidates := make([]string, 0, 3)
	for _, v := range []string{uin, pUin, "o" + uin} {
		if v != "" && !containsString(uinCandidates, v) {
			uinCandidates = append(uinCandidates, v)
		}
	}
	skeyCandidates := make([]string, 0, 2)
	for _, v := range []string{pSkey, pSkeyAlt} {
		if v != "" && !containsString(skeyCandidates, v) {
			skeyCandidates = append(skeyCandidates, v)
		}
	}

	code, lastErr := qqAuthorizeCode(ctx, cookies, uinCandidates, skeyCandidates)
	if code == "" {
		return "", lastErr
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
	musicUin := stripQQPrefix(firstNonEmpty(str(info["str_musicid"]), str(info["musicid"])))
	if key == "" || musicUin == "" {
		return "", fmt.Errorf("QQ 音乐登录失败：未返回 musickey / musicid")
	}

	cookie := "uin=" + musicUin + "; qm_keyst=" + key + "; qqmusic_key=" + key +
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
