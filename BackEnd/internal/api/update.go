package api

import (
	"archive/zip"
	"ar-musicapi/internal/httpx"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// GitHub 仓库信息（可按需 fork 修改）。
const (
	githubRepo   = "iyiyus/AR-MusicAPI"
	githubAPIURL = "https://api.github.com/repos/" + githubRepo + "/releases/latest"
)

// ReleaseInfo 版本信息。
type ReleaseInfo struct {
	Tag       string `json:"tag_name"`
	Name      string `json:"name"`
	Body      string `json:"body"`
	Published string `json:"published_at"`
	AssetURL  string `json:"asset_url"`
	AssetName string `json:"asset_name"`
	HasAsset  bool   `json:"has_asset"`
}

// githubRelease 仅解析需要的字段。
type githubRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// httpClient 更新专用客户端，带超时避免挂死。
func updateHTTPClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Minute}
}

// fetchLatestRelease 读取 GitHub 最新 Release，自动挑选 linux-amd64 zip。
func fetchLatestRelease(ctx context.Context) (*ReleaseInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPIURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "AR-MusicAPI-Updater")
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := updateHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("访问 GitHub 失败: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GitHub 返回状态 %d", resp.StatusCode)
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("解析 GitHub 响应失败: %v", err)
	}

	info := &ReleaseInfo{
		Tag: rel.TagName, Name: rel.Name, Body: rel.Body, Published: rel.PublishedAt,
	}
	// 挑选合适的构建包：优先 linux-amd64.zip，其次任意 linux*.zip。
	candidates := make([]struct{ name, url string }, 0, len(rel.Assets))
	for _, a := range rel.Assets {
		lower := strings.ToLower(a.Name)
		if strings.HasSuffix(lower, ".zip") && strings.Contains(lower, "linux") {
			candidates = append(candidates, struct{ name, url string }{a.Name, a.BrowserDownloadURL})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		iAMD := strings.Contains(strings.ToLower(candidates[i].name), "amd64")
		jAMD := strings.Contains(strings.ToLower(candidates[j].name), "amd64")
		if iAMD != jAMD {
			return iAMD
		}
		return candidates[i].name < candidates[j].name
	})
	if len(candidates) > 0 {
		info.AssetName = candidates[0].name
		info.AssetURL = candidates[0].url
		info.HasAsset = true
	}
	return info, nil
}

// handleUpdateCheck 检查 GitHub 最新版本（需鉴权）。
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	info, err := fetchLatestRelease(ctx)
	if err != nil {
		httpx.Fail(w, httpx.CodeServerError, err.Error())
		return
	}
	info.Body = truncate(info.Body, 2000)
	httpx.OK(w, info)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// handleUpdateRun 从 GitHub 下载最新构建包并执行替换（需鉴权）。
func (s *Server) handleUpdateRun(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL         string `json:"url"`
		ServiceName string `json:"serviceName"`
	}
	_ = httpx.DecodeJSON(r, &req)

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()

	url := strings.TrimSpace(req.URL)
	if url == "" {
		info, err := fetchLatestRelease(ctx)
		if err != nil {
			httpx.Fail(w, httpx.CodeServerError, err.Error())
			return
		}
		if !info.HasAsset {
			httpx.Fail(w, httpx.CodeNotFound, "最新 Release 未找到 linux-amd64 构建包")
			return
		}
		url = info.AssetURL
	}
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		httpx.Fail(w, httpx.CodeBadRequest, "下载链接必须是 http(s) 地址")
		return
	}

	// 下载到临时目录。
	tmpRoot, err := os.MkdirTemp("", "ar-musicapi-update-")
	if err != nil {
		httpx.Fail(w, httpx.CodeServerError, "创建临时目录失败: "+err.Error())
		return
	}
	defer os.RemoveAll(tmpRoot)

	zipPath := filepath.Join(tmpRoot, "release.zip")
	if err := downloadFile(ctx, url, zipPath); err != nil {
		httpx.Fail(w, httpx.CodeServerError, "下载构建包失败: "+err.Error())
		return
	}

	extractDir := filepath.Join(tmpRoot, "extract")
	if err := os.MkdirAll(extractDir, 0755); err != nil {
		httpx.Fail(w, httpx.CodeServerError, err.Error())
		return
	}
	if err := unzipSafe(zipPath, extractDir); err != nil {
		httpx.Fail(w, httpx.CodeServerError, "解压构建包失败: "+err.Error())
		return
	}

	replaced, err := applyRelease(extractDir)
	if err != nil {
		httpx.Fail(w, httpx.CodeServerError, "替换文件失败: "+err.Error())
		return
	}

	service := strings.TrimSpace(req.ServiceName)
	if service == "" && s.store != nil {
		service, _ = s.store.GetSetting(ctx, "service_name")
	}
	if service == "" && s.cfg != nil {
		service = s.cfg.Extra.ServiceName
	}
	if service == "" {
		service = "ar-musicapi"
	}

	// 延迟重启：优先 systemd，失败则进程自退由守护进程拉起。
	go func() {
		time.Sleep(2 * time.Second)
		if out, err := exec.Command("systemctl", "restart", service).CombinedOutput(); err != nil {
			_ = out
			// systemd 不可用时自退，由外部守护（宝塔/进程守护）拉起。
			os.Exit(0)
		}
	}()

	httpx.OK(w, map[string]interface{}{
		"replaced": replaced,
		"service":  service,
		"restart":  "正在重启，请稍候刷新页面",
	})
}

// downloadFile 下载文件到指定路径。
func downloadFile(ctx context.Context, url, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "AR-MusicAPI-Updater")
	resp, err := updateHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, io.LimitReader(resp.Body, 200<<20))
	return err
}

// unzipSafe 安全解压，拒绝路径穿越。
func unzipSafe(zipPath, dst string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	dstAbs, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	for _, f := range r.File {
		name := filepath.Clean(f.Name)
		if strings.HasPrefix(name, "..") || filepath.IsAbs(name) {
			return fmt.Errorf("非法路径: %s", f.Name)
		}
		target := filepath.Join(dstAbs, name)
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, f.Mode())
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		out.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

// applyRelease 将解压产物替换到当前部署目录。
//
// 部署目录结构（与宝塔截图一致）：
//
//	/www/wwwroot/<域名>/
//	├── ar-musicapi   ← 二进制直接在根目录（当前进程）
//	└── web/          ← 前端静态文件（同级）
//
// GitHub 构建包结构：
//
//	ar-musicapi-linux-amd64.zip
//	├── api/ar-musicapi
//	├── db/schema.sql
//	└── web/
//
// 更新时只替换 ar-musicapi 与 web/，config.json、uploads/ 等一律保留。
func applyRelease(extractDir string) ([]string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	exe, _ = filepath.Abs(exe)
	exeDir := filepath.Dir(exe) // 部署根目录

	// 从构建包中定位二进制：优先 api/ar-musicapi，兼容根目录 ar-musicapi。
	binSrc := firstExisting(
		filepath.Join(extractDir, "api", "ar-musicapi"),
		filepath.Join(extractDir, "ar-musicapi"))
	if binSrc == "" {
		return nil, fmt.Errorf("构建包中未找到 ar-musicapi 二进制（期望 api/ar-musicapi 或 ar-musicapi）")
	}

	// 从构建包中定位前端：web/（包内标准位置）。
	webSrc := firstExistingDir(filepath.Join(extractDir, "web"))

	var replaced []string

	// 替换前端：覆盖到二进制同级的 web/，保留 uploads / config 等现有文件。
	if webSrc != "" {
		webDst := filepath.Join(exeDir, "web")
		if err := os.MkdirAll(webDst, 0755); err != nil {
			return nil, fmt.Errorf("创建 web 目录失败: %v", err)
		}
		if err := copyDir(webSrc, webDst); err != nil {
			return nil, fmt.Errorf("替换 web 失败: %v", err)
		}
		replaced = append(replaced, "web")
	}

	// 替换后端二进制：先写 .new 再 rename（Linux 允许覆盖运行中的文件）。
	newBin := exe + ".new"
	if err := copyFile(binSrc, newBin, 0755); err != nil {
		return nil, fmt.Errorf("写入新二进制失败: %v", err)
	}
	if err := os.Rename(newBin, exe); err != nil {
		_ = os.Remove(newBin)
		return nil, fmt.Errorf("替换二进制失败: %v", err)
	}
	replaced = append(replaced, "server")

	return replaced, nil
}

func firstExisting(paths ...string) string {
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func firstExistingDir(paths ...string) string {
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			return p
		}
	}
	return ""
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// copyDir 递归覆盖复制，目标中多余文件保留（避免误删上传内容）。
func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		return copyFile(path, target, info.Mode().Perm())
	})
}
