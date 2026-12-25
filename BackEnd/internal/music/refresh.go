package music

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------- Cookie 工具

// setCookieValue 覆盖或追加 Cookie 中的某个键，保留其余字段。
func setCookieValue(raw, key, val string) string {
	parts := splitCookie(raw)
	found := false
	for i, part := range parts {
		if cookieKey(part) == key {
			parts[i] = key + "=" + val
			found = true
			break
		}
	}
	if !found {
		parts = append(parts, key+"="+val)
	}
	return strings.Join(parts, "; ")
}

// setCookieIfNotEmpty 仅在新值非空时写入，避免空值覆盖有效凭据。
func setCookieIfNotEmpty(raw, key, val string) string {
	if strings.TrimSpace(val) == "" {
		return raw
	}
	return setCookieValue(raw, key, val)
}

func splitCookie(raw string) []string {
	parts := make([]string, 0, 8)
	for _, p := range strings.Split(raw, ";") {
		p = strings.TrimSpace(p)
		if p != "" {
			parts = append(parts, p)
		}
	}
	return parts
}

func cookieKey(part string) string {
	idx := strings.IndexByte(part, '=')
	if idx <= 0 {
		return strings.TrimSpace(part)
	}
	return strings.TrimSpace(part[:idx])
}

var cookieAttrs = map[string]bool{
	"path": true, "domain": true, "expires": true, "max-age": true,
	"httponly": true, "secure": true, "samesite": true, "priority": true,
}

// mergeSetCookies 把 Set-Cookie 响应头中的有效键值合并回 Cookie 串。
func mergeSetCookies(raw string, headers []string) string {
	next := raw
	for _, h := range headers {
		pair := strings.TrimSpace(strings.SplitN(h, ";", 2)[0])
		idx := strings.IndexByte(pair, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(pair[:idx])
		val := strings.TrimSpace(pair[idx+1:])
		if key == "" || val == "" || cookieAttrs[strings.ToLower(key)] {
			continue
		}
		next = setCookieValue(next, key, val)
	}
	return next
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func stripQQPrefix(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "o") || strings.HasPrefix(s, "O") {
		s = s[1:]
	}
	return strings.TrimLeft(s, "0")
}

func parseFlexInt(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// ---------------------------------------------------------------- QQ 音乐续期

// Refresh 使用 music.login.LoginServer.Login（loginMode=2）续期 music_key。
//
// 关键前提：Cookie 中必须包含扫码登录下发的 qm_refresh_key 或
// psrf_qqrefresh_token / wxrefresh_token；refresh_key 每次续期会轮换，必须整体回写。
func (QQMusic) Refresh(ctx context.Context, cookie string) (string, error) {
	musicKey := firstNonEmpty(cookieValue(cookie, "qm_keyst"), cookieValue(cookie, "qqmusic_key"))
	refreshKey := firstNonEmpty(cookieValue(cookie, "qm_refresh_key"), cookieValue(cookie, "refresh_key"))
	refreshToken := firstNonEmpty(
		cookieValue(cookie, "psrf_qqrefresh_token"),
		cookieValue(cookie, "wxrefresh_token"),
		cookieValue(cookie, "refresh_token"),
	)
	if musicKey == "" || (refreshKey == "" && refreshToken == "") {
		return "", ErrNoRefreshToken
	}

	uin := stripQQPrefix(firstNonEmpty(
		cookieValue(cookie, "uin"), cookieValue(cookie, "wxuin"),
		cookieValue(cookie, "p_uin"), cookieValue(cookie, "qm_str_musicid"),
	))
	loginType := 2 // QQ 登录
	if strings.HasPrefix(musicKey, "W_X_") || cookieValue(cookie, "wxuin") != "" ||
		cookieValue(cookie, "wxopenid") != "" || cookieValue(cookie, "wxrefresh_token") != "" {
		loginType = 1 // 微信登录
	}

	openID := firstNonEmpty(cookieValue(cookie, "psrf_qqopenid"), cookieValue(cookie, "wxopenid"))
	unionID := firstNonEmpty(cookieValue(cookie, "psrf_qqunionid"), cookieValue(cookie, "wxunionid"))
	accessToken := firstNonEmpty(cookieValue(cookie, "psrf_qqaccess_token"), cookieValue(cookie, "wxaccess_token"))
	expiredIn := parseFlexInt(firstNonEmpty(
		cookieValue(cookie, "psrf_access_token_expiresAt"),
		cookieValue(cookie, "psrf_musickey_createtime"),
	))

	var param map[string]interface{}
	if loginType == 1 {
		param = map[string]interface{}{
			"musickey":     musicKey,
			"str_musicid":  uin,
			"openid":       openID,
			"unionid":      unionID,
			"refresh_key":  refreshKey,
			"refresh_token": refreshToken,
			"loginMode":    2,
		}
	} else {
		param = map[string]interface{}{
			"musickey":      musicKey,
			"musicid":       parseFlexInt(uin),
			"str_musicid":   uin,
			"openid":        openID,
			"access_token":  accessToken,
			"refresh_token": refreshToken,
			"refresh_key":   refreshKey,
			"expired_in":    expiredIn,
			"loginMode":     2,
		}
	}

	payload := map[string]interface{}{
		"comm": map[string]interface{}{
			"uin":          uin,
			"format":       "json",
			"ct":           24,
			"cv":           0,
			"tmeLoginType": loginType,
		},
		"req": map[string]interface{}{
			"module": "music.login.LoginServer",
			"method": "Login",
			"param":  param,
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	reqURL := "https://u.y.qq.com/cgi-bin/musicu.fcg?g_tk=" + strconv.FormatUint(uint64(qqMusicGTK(musicKey)), 10)
	data, err := doRequest(ctx, reqURL, httpOptions{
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
		return "", err
	}
	out, err := parseJSON(data)
	if err != nil {
		return "", err
	}
	if code := str(dig(out, "req", "code")); code != "" && code != "0" {
		return "", fmt.Errorf("QQ音乐续期失败（code %s）", code)
	}
	info := obj(dig(out, "req", "data"))
	newKey := str(info["musickey"])
	if newKey == "" {
		return "", errors.New("QQ音乐续期未返回新的 musickey，请重新扫码登录")
	}

	next := setCookieValue(cookie, "qm_keyst", newKey)
	next = setCookieValue(next, "qqmusic_key", newKey)
	// refresh_key 会轮换，必须写回；若本次未下发则保留旧值。
	next = setCookieIfNotEmpty(next, "qm_refresh_key", str(info["refresh_key"]))
	next = setCookieIfNotEmpty(next, "euin", str(info["encryptUin"]))
	next = setCookieIfNotEmpty(next, "tmeLoginType", strconv.Itoa(loginType))
	if id := stripQQPrefix(firstNonEmpty(str(info["str_musicid"]), str(info["musicid"]), uin)); id != "" {
		next = setCookieValue(next, "uin", id)
		if loginType == 1 {
			next = setCookieValue(next, "wxuin", id)
		}
	}
	if loginType == 1 {
		next = setCookieIfNotEmpty(next, "wxopenid", str(info["openid"]))
		next = setCookieIfNotEmpty(next, "wxrefresh_token", str(info["refresh_token"]))
	} else {
		next = setCookieIfNotEmpty(next, "psrf_qqopenid", str(info["openid"]))
		next = setCookieIfNotEmpty(next, "psrf_qqunionid", str(info["unionid"]))
		next = setCookieIfNotEmpty(next, "psrf_qqrefresh_token", str(info["refresh_token"]))
		next = setCookieIfNotEmpty(next, "psrf_qqaccess_token", str(info["access_token"]))
		if v := parseFlexInt(str(info["expired_at"])); v > 0 {
			next = setCookieValue(next, "psrf_access_token_expiresAt", strconv.FormatInt(v, 10))
		}
	}
	if v := parseFlexInt(str(info["musickeyCreateTime"])); v > 0 {
		next = setCookieValue(next, "psrf_musickey_createtime", strconv.FormatInt(v, 10))
	}
	return next, nil
}

// ---------------------------------------------------------------- 网易云续期

const (
	neteasePresetKey  = "0CoJUm6Qyw8W8jud"
	neteaseIV         = "0102030405060708"
	neteaseModulusHex = "e0b509f6259df8642dbc35662901477df22677ec152b5ff68ace615bb7b725152b3ab17a876aea8a5aa76d2e417629ec4ee341f56135fccf695280104e0312ecbda92557c93870114af6c9d05c4f7f0c3685b7a46bee255932575cce10b424d813cfe4875d3e82047b97ddef52741d546b8e289dc6935b3ece0462db0a22b8e7"
)

// Refresh 调用 /weapi/login/token/refresh 刷新登录态，从 Set-Cookie 中取回新的 MUSIC_U。
func (NetEase) Refresh(ctx context.Context, cookie string) (string, error) {
	if cookieValue(cookie, "MUSIC_U") == "" {
		return "", ErrNoRefreshToken
	}
	csrf := cookieValue(cookie, "__csrf")
	form, err := neteaseWeAPIForm(`{"csrf_token":"` + csrf + `"}`)
	if err != nil {
		return "", err
	}
	data, headers, err := doRequestWithHeaders(ctx, "https://music.163.com/weapi/login/token/refresh", httpOptions{
		Method: http.MethodPost,
		Body:   form.Encode(),
		Cookie: cookie,
		Headers: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Referer":      "https://music.163.com/",
			"Origin":       "https://music.163.com",
		},
	})
	if err != nil {
		return "", err
	}
	out, err := parseJSON(data)
	if err != nil {
		return "", err
	}
	if code := str(out["code"]); code != "" && code != "200" {
		return "", fmt.Errorf("网易云续期失败（code %s）", code)
	}
	next := mergeSetCookies(cookie, headers.Values("Set-Cookie"))
	if cookieValue(next, "MUSIC_U") == "" {
		return "", errors.New("网易云未下发新的 MUSIC_U")
	}
	return next, nil
}

// neteaseWeAPIForm 复刻网易云 weapi 加密：两次 AES-CBC + Base64，再对逆转密钥做无填充 RSA。
func neteaseWeAPIForm(text string) (url.Values, error) {
	const base62 = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	buf := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return nil, err
	}
	secret := make([]byte, 16)
	for i, b := range buf {
		secret[i] = base62[int(b)%len(base62)]
	}

	first := aesCBCBase64([]byte(text), []byte(neteasePresetKey), []byte(neteaseIV))
	params := aesCBCBase64([]byte(first), secret, []byte(neteaseIV))

	n, ok := new(big.Int).SetString(neteaseModulusHex, 16)
	if !ok {
		return nil, errors.New("网易云 RSA 模数无效")
	}
	rev := make([]byte, len(secret))
	for i, b := range secret {
		rev[len(secret)-1-i] = b
	}
	c := new(big.Int).Exp(new(big.Int).SetBytes(rev), big.NewInt(65537), n)
	return url.Values{
		"params":     {params},
		"encSecKey":  {fmt.Sprintf("%0256x", c)},
	}, nil
}

func aesCBCBase64(plain, key, iv []byte) string {
	block, err := aes.NewCipher(key)
	if err != nil {
		return ""
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := make([]byte, len(plain)+pad)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(pad)
	}
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, padded)
	return base64.StdEncoding.EncodeToString(out)
}

// ---------------------------------------------------------------- 酷狗续期

const (
	kgRefreshKey    = "90b8382a1bb4ccdcf063102053fd75b8"
	kgRefreshIV     = "f063102053fd75b8"
	kgRefreshT3     = "MCwwLDAsMCwwLDAsMCwwLDA="
	kgPublicKeyPEM  = "-----BEGIN PUBLIC KEY-----\nMIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDIAG7QOELSYoIJvTFJhMpe1s/gbjDJX51HBNnEl5HXqTW6lQ7LC8jr9fWZTwusknp+sVGzwd40MwP6U5yDE27M/X1+UR4tvOGOqp94TJtQ1EPnWGWXngpeIW5GxoQGao1rmYWAu6oi1z9XkChrsUdC6DJE5E221wf/4WLFxwAtRQIDAQAB\n-----END PUBLIC KEY-----"
)

// Refresh 复刻酷狗 /v5/login_by_token，使用当前 token + userid 换取新 token。
func (KuGou) Refresh(ctx context.Context, cookie string) (string, error) {
	token := firstNonEmpty(cookieValue(cookie, "t"), cookieValue(cookie, "token"))
	if token == "" {
		return "", ErrNoRefreshToken
	}
	userID := firstNonEmpty(cookieValue(cookie, "userid"), cookieValue(cookie, "KugooID"))
	if userID == "" {
		userID = "0"
	}
	dfid := firstNonEmpty(cookieValue(cookie, "kg_dfid"), cookieValue(cookie, "dfid"))
	if dfid == "" {
		dfid = "-"
	}

	nowMs := time.Now().UnixMilli()
	p3, err := kgAESEncryptHex(fmt.Sprintf(`{"clienttime":%d,"token":%q}`, nowMs/1000, token), kgRefreshKey, kgRefreshIV)
	if err != nil {
		return "", err
	}

	tmpBytes := make([]byte, 8)
	if _, err := io.ReadFull(rand.Reader, tmpBytes); err != nil {
		return "", err
	}
	tmpKey := hex.EncodeToString(tmpBytes) // 16 位小写十六进制，与官方 JS 一致
	md5Key := fmt.Sprintf("%x", md5.Sum([]byte(tmpKey)))
	params, err := kgAESEncryptHex("{}", md5Key, md5Key[len(md5Key)-16:])
	if err != nil {
		return "", err
	}
	pk, err := kgRSARawHex(fmt.Sprintf(`{"clienttime_ms":%d,"key":%q}`, nowMs, tmpKey), kgPublicKeyPEM)
	if err != nil {
		return "", err
	}

	form := url.Values{
		"dfid":          {dfid},
		"p3":            {p3},
		"plat":          {"1"},
		"t1":            {"0"},
		"t2":            {"0"},
		"t3":            {kgRefreshT3},
		"pk":            {pk},
		"params":        {params},
		"userid":        {userID},
		"clienttime_ms": {strconv.FormatInt(nowMs, 10)},
	}

	data, _, err := doRequestWithHeaders(ctx, "https://login.user.kugou.com/v5/login_by_token", httpOptions{
		Method: http.MethodPost,
		Body:   form.Encode(),
		Cookie: cookie,
		Headers: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"x-router":     "login.user.kugou.com",
			"User-Agent":   "Android16-1070-11440-130-0-LOGIN-wifi",
		},
	})
	if err != nil {
		return "", err
	}
	out, err := parseJSON(data)
	if err != nil {
		return "", err
	}
	if str(out["status"]) != "1" {
		return "", fmt.Errorf("酷狗续期失败（status %s, err_code %s）", str(out["status"]), str(out["error_code"]))
	}

	next := cookie
	info := obj(out["data"])
	if secu := str(info["secu_params"]); secu != "" {
		plain, err := kgAESDecryptHex(secu, md5Key, md5Key[len(md5Key)-16:])
		if err == nil {
			var kv map[string]interface{}
			if json.Unmarshal(plain, &kv) == nil {
				for _, k := range []string{"token", "userid", "KugooID", "vip_type", "vip_token", "t1"} {
					if v := str(kv[k]); v != "" {
						next = setCookieValue(next, k, v)
					}
				}
			} else if s := strings.TrimSpace(string(plain)); s != "" {
				next = setCookieValue(next, "t", s)
			}
		}
	}
	for _, k := range []string{"token", "userid", "vip_type", "vip_token", "t1"} {
		if v := str(info[k]); v != "" {
			if k == "token" {
				k = "t"
			}
			next = setCookieValue(next, k, v)
		}
	}
	if cookieValue(next, "t") == "" && cookieValue(next, "token") == "" {
		return "", errors.New("酷狗续期未返回新的 token")
	}
	return next, nil
}

// kgAESEncryptHex 酷狗 AES-CBC（key/iv 按字面 ASCII 字节使用），输出小写十六进制。
func kgAESEncryptHex(plain, key, iv string) (string, error) {
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", err
	}
	if len(iv) != aes.BlockSize {
		return "", errors.New("酷狗 AES IV 长度不正确")
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := make([]byte, len(plain)+pad)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(pad)
	}
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, []byte(iv)).CryptBlocks(out, padded)
	return hex.EncodeToString(out), nil
}

func kgAESDecryptHex(dataHex, key, iv string) ([]byte, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(dataHex))
	if err != nil {
		return nil, err
	}
	if len(raw)%aes.BlockSize != 0 {
		return nil, errors.New("酷狗密文长度不正确")
	}
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(raw))
	cipher.NewCBCDecrypter(block, []byte(iv)).CryptBlocks(out, raw)
	pad := int(out[len(out)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(out) {
		return nil, errors.New("酷狗解密填充不正确")
	}
	return out[:len(out)-pad], nil
}

// kgRSARawHex 1024 位无填充 RSA（左补 0 到大端块后取模幂）。
func kgRSARawHex(text, pemStr string) (string, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return "", errors.New("酷狗 RSA 公钥无效")
	}
	pubAny, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return "", err
	}
	pub, ok := pubAny.(*rsa.PublicKey)
	if !ok {
		return "", errors.New("酷狗 RSA 公钥类型不正确")
	}
	k := (pub.N.BitLen() + 7) / 8
	if len(text) > k {
		return "", errors.New("酷狗 RSA 明文过长")
	}
	padded := make([]byte, k)
	copy(padded, text)
	c := new(big.Int).Exp(new(big.Int).SetBytes(padded), big.NewInt(int64(pub.E)), pub.N)
	return fmt.Sprintf("%0*x", k*2, c), nil
}

// httpNoRedirect 用于需要读取 302 Location 的扫码登录流程。
var httpNoRedirect = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}
