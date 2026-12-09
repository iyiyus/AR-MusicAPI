package api

import (
	"ar-musicapi/internal/httpx"
	"ar-musicapi/internal/install"
	"context"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// handleInstallStatus 安装状态（无需鉴权）。
func (s *Server) handleInstallStatus(w http.ResponseWriter, r *http.Request) {
	data := map[string]interface{}{
		"installed": install.IsInstalled(),
		"github":    true,
	}
	if s.cfg != nil {
		data["service_name"] = s.cfg.Extra.ServiceName
	}
	httpx.OK(w, data)
}

// handleInstallCheckDB 测试数据库连接（无需鉴权）。
func (s *Server) handleInstallCheckDB(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Host     string `json:"host"`
		Port     string `json:"port"`
		User     string `json:"user"`
		Password string `json:"password"`
		DBName   string `json:"dbName"`
	}
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(w, httpx.CodeBadRequest, "参数错误: "+err.Error())
		return
	}
	if err := install.CheckDB(context.Background(), install.DSN(req.Host, req.Port, req.User, req.Password, req.DBName)); err != nil {
		httpx.Fail(w, httpx.CodeServerError, "数据库连接失败: "+err.Error())
		return
	}
	httpx.OKMsg(w, "连接成功", map[string]interface{}{"connected": true})
}

// handleInstallRegisterSystemd 注册 systemd 服务（无需鉴权，仅安装阶段）。
func (s *Server) handleInstallRegisterSystemd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ServiceName string `json:"serviceName"`
	}
	_ = httpx.DecodeJSON(r, &req)
	if req.ServiceName == "" && s.cfg != nil {
		req.ServiceName = s.cfg.Extra.ServiceName
	}
	res, err := install.RegisterSystemd(req.ServiceName)
	if err != nil {
		httpx.Fail(w, httpx.CodeServerError, err.Error())
		return
	}
	httpx.OK(w, res)
}

// handleInstallRun 执行安装（无需鉴权，仅安装阶段）。
func (s *Server) handleInstallRun(w http.ResponseWriter, r *http.Request) {
	var req install.RunParams
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Fail(w, httpx.CodeBadRequest, "参数错误: "+err.Error())
		return
	}
	res, err := install.Run(r.Context(), req)
	if err != nil {
		httpx.Fail(w, httpx.CodeServerError, err.Error())
		return
	}

	// 安装成功后异步重启：优先 systemd，失败则进程自退由外部守护拉起。
	go func(service string) {
		time.Sleep(2 * time.Second)
		if service != "" {
			if out, err := exec.Command("systemctl", "restart", service).CombinedOutput(); err == nil {
				return
			} else if len(out) > 0 {
				_ = out
			}
		}
		// 无 systemd 时由守护进程 / 手动启动接管，这里不强制退出。
	}(strings.TrimSpace(req.ServiceName))

	httpx.OK(w, res)
}
