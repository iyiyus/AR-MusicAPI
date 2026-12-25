// Package install 负责首次安装引导：安装锁、环境写入、自动建表与 systemd 注册。
package install

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
)

const lockFileName = "install.lock"

// schemaSQL 与 db/schema.sql 保持一致，去掉 CREATE DATABASE / USE（DSN 已指定库）。
const schemaSQL = `
CREATE TABLE IF NOT EXISTS admins (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT,
  username VARCHAR(64) NOT NULL COMMENT '登录账号',
  password VARCHAR(255) NOT NULL COMMENT '密码哈希 bcrypt',
  nickname VARCHAR(64) DEFAULT '' COMMENT '昵称',
  avatar VARCHAR(500) DEFAULT '' COMMENT '头像',
  roles VARCHAR(255) DEFAULT 'R_SUPER' COMMENT '角色，逗号分隔',
  buttons VARCHAR(500) DEFAULT 'add,edit,delete,reset' COMMENT '按钮权限，逗号分隔',
  status TINYINT(1) DEFAULT 1 COMMENT '状态：1启用 0禁用',
  last_login_at DATETIME DEFAULT NULL COMMENT '最后登录时间',
  last_login_ip VARCHAR(50) DEFAULT '' COMMENT '最后登录IP',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_username (username)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='管理员表';

CREATE TABLE IF NOT EXISTS cookies (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT,
  source VARCHAR(50) NOT NULL COMMENT '音乐源',
  cookie TEXT NOT NULL COMMENT 'Cookie字符串',
  remark VARCHAR(255) DEFAULT '' COMMENT '备注',
  login_method VARCHAR(20) NOT NULL DEFAULT 'manual' COMMENT '登录方式：qr扫码/manual cookie登录',
  status TINYINT(1) DEFAULT 1 COMMENT '状态：1启用 0禁用',
  fail_count INT DEFAULT 0 COMMENT '连续失败次数',
  call_count INT DEFAULT 0 COMMENT '调用次数',
  last_used DATETIME DEFAULT NULL COMMENT '最后使用时间',
  refresh_at DATETIME DEFAULT NULL COMMENT '最后续期时间',
  refresh_error VARCHAR(255) NOT NULL DEFAULT '' COMMENT '最近一次续期失败原因',
  refresh_count INT NOT NULL DEFAULT 0 COMMENT '成功续期次数',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_cookies_source (source),
  KEY idx_cookies_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='Cookie池表';

CREATE TABLE IF NOT EXISTS api_logs (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT,
  source VARCHAR(50) NOT NULL COMMENT '音乐源',
  song_name VARCHAR(255) DEFAULT '' COMMENT '歌曲名',
  singer VARCHAR(255) NOT NULL DEFAULT '' COMMENT '歌手',
  song_id VARCHAR(120) NOT NULL DEFAULT '' COMMENT '歌曲ID',
  album_img VARCHAR(500) DEFAULT '' COMMENT '专辑图片URL',
  music_url VARCHAR(1000) NOT NULL DEFAULT '' COMMENT '播放直链',
  lyric_lrc MEDIUMTEXT NOT NULL COMMENT 'LRC歌词',
  request_params TEXT COMMENT '请求参数JSON',
  response_code INT DEFAULT NULL COMMENT '响应码',
  success TINYINT(1) DEFAULT 0 COMMENT '是否成功：1成功 0失败',
  error_msg TEXT COMMENT '错误信息',
  duration_ms INT DEFAULT 0 COMMENT '耗时毫秒',
  ip VARCHAR(50) DEFAULT '' COMMENT 'IP地址',
  user_agent TEXT COMMENT '用户代理',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_logs_source (source),
  KEY idx_logs_success (success),
  KEY idx_logs_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='API调用日志表';

CREATE TABLE IF NOT EXISTS settings (
  id INT UNSIGNED NOT NULL AUTO_INCREMENT,
  key_name VARCHAR(100) NOT NULL COMMENT '配置键名',
  key_value TEXT COMMENT '配置值',
  updated_at DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_key_name (key_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='系统配置表';

INSERT INTO settings (key_name, key_value) VALUES
  ('default_source','qqmusic'),('site_name','AR-musicAPI'),('site_icon',''),
  ('log_retention_days','30'),('auto_switch_cookie','1'),
  ('cookie_fail_threshold','3'),('auto_refresh_cookie','1'),
  ('cookie_refresh_hours','12'),('allow_public_api','1')
ON DUPLICATE KEY UPDATE key_value = VALUES(key_value);
`

// RunParams 安装参数。
type RunParams struct {
	DBHost       string `json:"dbHost"`
	DBPort       string `json:"dbPort"`
	DBUser       string `json:"dbUser"`
	DBPassword   string `json:"dbPassword"`
	DBName       string `json:"dbName"`
	ServerPort   string `json:"serverPort"`
	ServiceName  string `json:"serviceName"`
	SiteName     string `json:"siteName"`
	AdminUser    string `json:"adminUser"`
	AdminPwd     string `json:"adminPwd"`
	JWTSecret    string `json:"jwtSecret"`
}

// Result 安装结果。
type Result struct {
	AdminUser   string `json:"adminUser"`
	AdminPwd    string `json:"adminPwd"`
	ServerPort  string `json:"serverPort"`
	SiteName    string `json:"siteName"`
	ServiceName string `json:"serviceName"`
	JWTSecret   string `json:"jwtSecret"`
}

// exeDir 返回可执行文件所在目录。
func exeDir() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	cwd, _ := os.Getwd()
	return cwd
}

// EnvPath 返回 .env 文件路径。
func EnvPath() string { return filepath.Join(exeDir(), ".env") }

// LockPath 返回 install.lock 文件路径。
func LockPath() string { return filepath.Join(exeDir(), lockFileName) }

// IsInstalled 是否已安装。
func IsInstalled() bool {
	if _, err := os.Stat(LockPath()); err == nil {
		return true
	}
	_, err := os.Stat(lockFileName)
	return err == nil
}

// LoadEnv 读取 .env 到环境变量（不覆盖已有变量）。参照 UDID 项目实现。
func LoadEnv() {
	candidates := []string{".env", filepath.Join("..", ".env"), EnvPath()}
	if d := exeDir(); d != "" {
		candidates = append(candidates, filepath.Join(d, "..", ".env"))
	}
	for _, path := range candidates {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.SplitN(line, "=", 2)
			if len(parts) != 2 {
				continue
			}
			key := strings.TrimSpace(parts[0])
			val := strings.TrimSpace(parts[1])
			val = strings.Trim(val, "\"'")
			if os.Getenv(key) == "" {
				_ = os.Setenv(key, val)
			}
		}
		_ = scanner.Err()
		_ = f.Close()
	}
}

// DSN 根据参数生成 MySQL DSN。
func DSN(host, port, user, password, name string) string {
	if port == "" {
		port = "3306"
	}
	return fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=true&loc=Local",
		user, password, host, port, name)
}

// CheckDB 测试数据库连接。
func CheckDB(ctx context.Context, dsn string) error {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return db.PingContext(ctx)
}

// randomSecret 生成随机 JWT 密钥。
func randomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("ar-musicapi-secret-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

var serviceNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Run 执行安装：建表、建管理员、写 .env 与 install.lock。
func Run(ctx context.Context, p RunParams) (*Result, error) {
	if IsInstalled() {
		return nil, fmt.Errorf("系统已安装")
	}
	if strings.TrimSpace(p.DBHost) == "" || strings.TrimSpace(p.DBUser) == "" || strings.TrimSpace(p.DBName) == "" {
		return nil, fmt.Errorf("请填写完整的数据库信息")
	}
	p.ServerPort = strings.TrimSpace(p.ServerPort)
	if p.ServerPort == "" {
		p.ServerPort = "8080"
	}
	p.ServiceName = strings.TrimSpace(p.ServiceName)
	if p.ServiceName == "" {
		p.ServiceName = "ar-musicapi"
	}
	if !serviceNameRe.MatchString(p.ServiceName) {
		return nil, fmt.Errorf("服务名只能包含字母、数字、点、下划线和短横线")
	}
	p.SiteName = strings.TrimSpace(p.SiteName)
	if p.SiteName == "" {
		p.SiteName = "AR-musicAPI"
	}
	p.AdminUser = strings.TrimSpace(p.AdminUser)
	if p.AdminUser == "" {
		p.AdminUser = "admin"
	}
	if p.AdminPwd == "" {
		p.AdminPwd = "admin123"
	}
	p.JWTSecret = strings.TrimSpace(p.JWTSecret)
	if p.JWTSecret == "" {
		p.JWTSecret = randomSecret()
	}

	dsn := DSN(p.DBHost, p.DBPort, p.DBUser, p.DBPassword, p.DBName)
	if err := CheckDB(ctx, dsn); err != nil {
		return nil, fmt.Errorf("数据库连接失败: %v", err)
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	// 逐条执行建表语句（go-sql-driver 默认不支持多语句）。
	for _, stmt := range strings.Split(schemaSQL, ";") {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		clean := strings.Builder{}
		for _, line := range strings.Split(stmt, "\n") {
			t := strings.TrimSpace(line)
			if t == "" || strings.HasPrefix(t, "--") {
				continue
			}
			clean.WriteString(t)
			clean.WriteByte('\n')
		}
		s := strings.TrimSpace(clean.String())
		if s == "" {
			continue
		}
		if _, err := db.ExecContext(ctx, s); err != nil {
			return nil, fmt.Errorf("初始化表结构失败: %v", err)
		}
	}

	// 管理员：先删后插，确保密码生效。
	hash, err := bcrypt.GenerateFromPassword([]byte(p.AdminPwd), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("密码加密失败: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM admins WHERE username = ?`, p.AdminUser); err != nil {
		return nil, fmt.Errorf("创建管理员失败: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO admins (username, password, nickname, roles, buttons) VALUES (?, ?, ?, ?, ?)`,
		p.AdminUser, string(hash), "超级管理员", "R_SUPER", "add,edit,delete,reset"); err != nil {
		return nil, fmt.Errorf("创建管理员失败: %v", err)
	}

	if _, err := db.ExecContext(ctx,
		`INSERT INTO settings (key_name, key_value) VALUES ('site_name', ?), ('service_name', ?)
		 ON DUPLICATE KEY UPDATE key_value = VALUES(key_value)`, p.SiteName, p.ServiceName); err != nil {
		return nil, fmt.Errorf("写入站点设置失败: %v", err)
	}

	// 写 .env：systemd EnvironmentFile 不支持引号，值一律不包裹引号。
	// 只写"连库/鉴权基础设施"必需项，与参考项目一致：
	// 管理员账号密码、站点名、服务名已写入数据库（admins / settings 表），
	// 重启后自动读取，不写 .env。JWT_SECRET 为安全随机密钥，等同于数据库密码级别。
	env := fmt.Sprintf(`SERVER_PORT=%s
SERVER_MODE=release
DB_HOST=%s
DB_PORT=%s
DB_USER=%s
DB_PASSWORD=%s
DB_NAME=%s
JWT_SECRET=%s
`,
		p.ServerPort, p.DBHost, p.DBPort, p.DBUser, p.DBPassword, p.DBName,
		p.JWTSecret)
	if err := os.WriteFile(EnvPath(), []byte(env), 0600); err != nil {
		return nil, fmt.Errorf("写入 .env 失败: %v", err)
	}
	if err := os.WriteFile(LockPath(), []byte("installed at "+time.Now().Format("2006-01-02 15:04:05")), 0644); err != nil {
		return nil, fmt.Errorf("写入安装锁失败: %v", err)
	}

	return &Result{
		AdminUser: p.AdminUser, AdminPwd: p.AdminPwd, ServerPort: p.ServerPort,
		SiteName: p.SiteName, ServiceName: p.ServiceName, JWTSecret: p.JWTSecret,
	}, nil
}

// RegisterSystemd 生成 systemd unit 并启用服务。
func RegisterSystemd(serviceName string) (map[string]string, error) {
	serviceName = strings.TrimSpace(serviceName)
	if serviceName == "" {
		serviceName = "ar-musicapi"
	}
	if !serviceNameRe.MatchString(serviceName) {
		return nil, fmt.Errorf("服务名不合法")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("获取程序路径失败: %v", err)
	}
	exe, _ = filepath.Abs(exe)
	workDir := filepath.Dir(exe)
	envFile := filepath.Join(workDir, ".env")
	unit := fmt.Sprintf(`[Unit]
Description=AR-musicAPI
After=network.target

[Service]
Type=simple
WorkingDirectory=%s
ExecStart=%s
Restart=always
RestartSec=5
EnvironmentFile=-%s

[Install]
WantedBy=multi-user.target
`, workDir, exe, envFile)
	unitPath := fmt.Sprintf("/etc/systemd/system/%s.service", serviceName)
	if err := os.WriteFile(unitPath, []byte(unit), 0644); err != nil {
		return nil, fmt.Errorf("写入服务文件失败: %v（请以 root 运行或手动执行 install-service.sh）", err)
	}
	_ = exec.Command("systemctl", "daemon-reload").Run()
	_ = exec.Command("systemctl", "enable", serviceName).Run()
	if out, err := exec.Command("systemctl", "restart", serviceName).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("服务启动失败: %s", strings.TrimSpace(string(out)))
	}
	return map[string]string{
		"serviceName": serviceName,
		"exePath":     exe,
		"workDir":     workDir,
		"unitPath":    unitPath,
	}, nil
}
