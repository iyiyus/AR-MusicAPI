package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ar-musicapi/internal/httpx"
	"ar-musicapi/internal/jwtx"
	"ar-musicapi/internal/music"
	"ar-musicapi/internal/store"
)

type refreshResult struct {
	ID     uint   `json:"id"`
	Source string `json:"source"`
	OK     bool   `json:"ok"`
	Msg    string `json:"msg"`
}

// refreshCookie 对单条 Cookie 执行一次续期；同一 ID 并发时只执行一次。
func (s *Server) refreshCookie(parent context.Context, id uint) refreshResult {
	s.refreshMu.Lock()
	if s.refreshing[id] {
		s.refreshMu.Unlock()
		return refreshResult{ID: id, OK: false, Msg: "正在续期中"}
	}
	s.refreshing[id] = true
	s.refreshMu.Unlock()
	defer func() {
		s.refreshMu.Lock()
		delete(s.refreshing, id)
		s.refreshMu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()

	c, err := s.store.GetCookieByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return refreshResult{ID: id, OK: false, Msg: "记录不存在"}
		}
		return refreshResult{ID: id, OK: false, Msg: "读取 Cookie 失败"}
	}
	searcher, ok := s.registry.Get(c.Source)
	if !ok {
		return refreshResult{ID: id, Source: c.Source, OK: false, Msg: "不支持的音乐源"}
	}
	refresher, ok := searcher.(music.Refresher)
	if !ok {
		return refreshResult{ID: id, Source: c.Source, OK: false, Msg: "该音乐源不支持自动续期"}
	}

	next, err := refresher.Refresh(ctx, c.Cookie)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, music.ErrNoRefreshToken) {
			msg = "缺少续期令牌，请在 Cookie 页面扫码登录"
		}
		_ = s.store.MarkCookieRefreshError(ctx, id, msg)
		log.Printf("[refresh] id=%d source=%s failed: %s", id, c.Source, msg)
		return refreshResult{ID: id, Source: c.Source, OK: false, Msg: msg}
	}
	if err := s.store.ReplaceCookieValue(ctx, id, next); err != nil {
		return refreshResult{ID: id, Source: c.Source, OK: false, Msg: "续期结果保存失败"}
	}
	log.Printf("[refresh] id=%d source=%s ok", id, c.Source)
	return refreshResult{ID: id, Source: c.Source, OK: true, Msg: "续期成功"}
}

// tryRefreshCookie 在点歌失败或拿不到直链时按需续期一次（限频 1 小时）。
func (s *Server) tryRefreshCookie(ctx context.Context, source, raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	enabled, err := s.store.GetSetting(ctx, "auto_refresh_cookie")
	if err == nil && enabled == "0" {
		return "", false
	}
	c, err := s.store.FindCookie(ctx, source, raw)
	if err != nil || c == nil {
		return "", false
	}
	if c.RefreshAt != nil && time.Since(*c.RefreshAt) < time.Hour {
		return "", false
	}
	searcher, ok := s.registry.Get(source)
	if !ok {
		return "", false
	}
	if _, ok := searcher.(music.Refresher); !ok {
		return "", false
	}
	res := s.refreshCookie(ctx, c.ID)
	if !res.OK {
		return "", false
	}
	updated, err := s.store.GetCookieByID(ctx, c.ID)
	if err != nil || updated == nil {
		return "", false
	}
	return updated.Cookie, true
}

// StartCookieRefresher 后台定时续期，保证长时间无人值守时登录态不过期。
func (s *Server) StartCookieRefresher(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(45 * time.Second):
	}
	s.refreshDueCookies(ctx)

	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.refreshDueCookies(ctx)
		}
	}
}

func (s *Server) refreshDueCookies(ctx context.Context) {
	enabled, err := s.store.GetSetting(ctx, "auto_refresh_cookie")
	if err == nil && enabled == "0" {
		return
	}
	hours := 12
	if raw, err := s.store.GetSetting(ctx, "cookie_refresh_hours"); err == nil && raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 168 {
			hours = n
		}
	}
	before := time.Now().Add(-time.Duration(hours) * time.Hour)
	list, err := s.store.ListCookiesForRefresh(ctx, before)
	if err != nil {
		log.Printf("[refresh] 查询待续期 Cookie 失败: %v", err)
		return
	}
	okCount, failCount := 0, 0
	for _, c := range list {
		if s.refreshCookie(ctx, c.ID).OK {
			okCount++
		} else {
			failCount++
		}
	}
	if len(list) > 0 {
		log.Printf("[refresh] 定时续期完成：成功 %d，失败 %d", okCount, failCount)
	}
}

// handleCookieRefresh 手动触发一条或多条 Cookie 续期。
func (s *Server) handleCookieRefresh(w http.ResponseWriter, r *http.Request, _ *jwtx.Claims) {
	var req idsRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(w, httpx.CodeBadRequest, "请求参数格式不正确")
		return
	}
	ids := req.all()
	if len(ids) == 0 {
		httpx.Fail(w, httpx.CodeBadRequest, "请选择要续期的记录")
		return
	}
	if len(ids) > 50 {
		httpx.Fail(w, httpx.CodeBadRequest, "单次最多续期 50 条")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 110*time.Second)
	defer cancel()

	results := make([]refreshResult, 0, len(ids))
	for _, id := range ids {
		results = append(results, s.refreshCookie(ctx, id))
	}
	httpx.OK(w, map[string]interface{}{"results": results})
}

// ---------------------------------------------------------------- 扫码登录（自动续期）

type qrSession struct {
	Source    string
	Key       string
	Image     string
	QRURL     string
	Jar       string // 网易云扫码会话 Cookie，轮询时持续累积
	CreatedAt time.Time
	ExpiresAt time.Time
}

type qrStartRequest struct {
	Source string `json:"source"`
}

func (s *Server) cleanQRSessions() {
	now := time.Now()
	for id, sess := range s.qrSessions {
		if now.After(sess.ExpiresAt.Add(5 * time.Minute)) {
			delete(s.qrSessions, id)
		}
	}
}

func randomSessionID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(buf)
}

// handleQRSignInStart 生成扫码登录二维码（QQ音乐 / 网易云音乐）。
func (s *Server) handleQRSignInStart(w http.ResponseWriter, r *http.Request, _ *jwtx.Claims) {
	var req qrStartRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(w, httpx.CodeBadRequest, "请求参数格式不正确")
		return
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "qqmusic"
	}
	if source != "qqmusic" && source != "wyy" {
		httpx.Fail(w, httpx.CodeBadRequest, "该音源暂不支持扫码登录，请直接粘贴 Cookie（酷狗支持 token 自动续期）")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	var info *music.QRSessionInfo
	var err error
	if source == "qqmusic" {
		info, err = music.QQQRStart(ctx)
	} else {
		info, err = music.NetEaseQRStart(ctx)
	}
	if err != nil {
		httpx.Fail(w, httpx.CodeServerError, "生成二维码失败："+err.Error())
		return
	}

	sess := &qrSession{
		Source:    source,
		Key:       info.Key,
		Image:     info.Image,
		QRURL:     info.QRURL,
		Jar:       info.Cookie,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(time.Duration(info.ExpiresIn) * time.Second),
	}
	id := randomSessionID()
	s.qrMu.Lock()
	s.cleanQRSessions()
	s.qrSessions[id] = sess
	s.qrMu.Unlock()

	httpx.OK(w, map[string]interface{}{
		"session_id": id,
		"source":     source,
		"image":      sess.Image,
		"url":        sess.QRURL,
		"expires_in": info.ExpiresIn,
	})
}

// handleQRSignInStatus 轮询扫码状态，成功后自动写入 Cookie 池（含刷新令牌）。
func (s *Server) handleQRSignInStatus(w http.ResponseWriter, r *http.Request, _ *jwtx.Claims) {
	id := httpx.QueryStr(r, "session_id")
	if id == "" {
		httpx.Fail(w, httpx.CodeBadRequest, "缺少 session_id")
		return
	}
	s.qrMu.Lock()
	s.cleanQRSessions()
	sess := s.qrSessions[id]
	s.qrMu.Unlock()
	if sess == nil {
		httpx.Fail(w, httpx.CodeNotFound, "二维码会话不存在或已过期")
		return
	}
	if time.Now().After(sess.ExpiresAt) {
		s.qrMu.Lock()
		delete(s.qrSessions, id)
		s.qrMu.Unlock()
		httpx.OK(w, map[string]interface{}{"status": "expired"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	var status, cookie string
	var err error
	if sess.Source == "qqmusic" {
		status, cookie, err = music.QQQRCheck(ctx, sess.Key)
	} else {
		var nextJar string
		status, cookie, nextJar, err = music.NetEaseQRCheck(ctx, sess.Key, sess.Jar)
		if nextJar != "" {
			s.qrMu.Lock()
			if cur := s.qrSessions[id]; cur != nil {
				cur.Jar = nextJar
			}
			s.qrMu.Unlock()
		}
	}
	if err != nil {
		log.Printf("[qr] source=%s failed: %v", sess.Source, err)
		httpx.OK(w, map[string]interface{}{"status": "error", "msg": err.Error()})
		return
	}
	if status != "confirmed" {
		httpx.OK(w, map[string]interface{}{"status": status})
		return
	}

	s.qrMu.Lock()
	delete(s.qrSessions, id)
	s.qrMu.Unlock()

	newID, err := s.store.InsertCookie(ctx, store.Cookie{
		Source:      sess.Source,
		Cookie:      cookie,
		LoginMethod: "qr",
		Status:      1,
	})
	if err != nil {
		httpx.ServerError(w, "登录成功但保存 Cookie 失败，请重试")
		return
	}
	httpx.OK(w, map[string]interface{}{
		"status": "confirmed",
		"id":     newID,
		"source": sess.Source,
	})
}
