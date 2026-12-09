// Package config 负责加载与校验服务配置。
//
// 配置来源优先级（高 -> 低）：
//  1. 显式环境变量（MUSIC_* 与无前缀的 SERVER_PORT / DB_* / JWT_SECRET 等）
//  2. .env 文件（可执行文件同目录优先，兼容 systemd EnvironmentFile）
//  3. config.json（旧版部署兼容）
//  4. 内置默认值
package config

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config 是服务全量配置。
type Config struct {
	Server   ServerConfig   `json:"server"`
	Database DatabaseConfig `json:"database"`
	JWT      JWTConfig      `json:"jwt"`
	Admin    AdminConfig    `json:"admin"`
	Extra    ExtraConfig    `json:"-"`
}

// ServerConfig HTTP 服务配置。
type ServerConfig struct {
	Port int    `json:"port"`
	Mode string `json:"mode"`
}

// DatabaseConfig MySQL 连接配置。
type DatabaseConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Name     string `json:"name"`
	Charset  string `json:"charset"`
}

// JWTConfig 令牌配置。
type JWTConfig struct {
	Secret       string `json:"secret"`
	ExpireHours  int    `json:"expire_hours"`
	RefreshHours int    `json:"refresh_hours"`
}

// AdminConfig 首次启动时自动创建的管理员账号。
type AdminConfig struct {
	DefaultUsername string `json:"default_username"`
	DefaultPassword string `json:"default_password"`
}

// ExtraConfig 安装引导写入的附加字段。
type ExtraConfig struct {
	ServiceName string
	SiteName    string
}

// DSN 生成 go-sql-driver/mysql 所需的数据源名称。
func (d DatabaseConfig) DSN() string {
	return fmt.Sprintf(
		"%s:%s@tcp(%s:%d)/%s?charset=%s&parseTime=true&loc=Local&timeout=5s&readTimeout=15s&writeTimeout=15s",
		d.User, d.Password, d.Host, d.Port, d.Name, d.Charset,
	)
}

// defaults 返回默认配置。
func defaults() *Config {
	return &Config{
		Server:   ServerConfig{Port: 8080, Mode: "debug"},
		Database: DatabaseConfig{Host: "127.0.0.1", Port: 3306, Charset: "utf8mb4"},
		JWT:      JWTConfig{ExpireHours: 24, RefreshHours: 168},
		Admin:    AdminConfig{DefaultUsername: "admin", DefaultPassword: "admin123"},
	}
}

// loadEnvFile 读取 .env 到环境变量（不覆盖已有变量）。
func loadEnvFile() {
	candidates := []string{".env", filepath.Join("..", ".env")}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, ".env"), filepath.Join(dir, "..", ".env"))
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
			val := strings.Trim(strings.TrimSpace(parts[1]), "\"'")
			if os.Getenv(key) == "" {
				_ = os.Setenv(key, val)
			}
		}
		_ = scanner.Err()
		_ = f.Close()
	}
}

// Load 读取配置文件（严格校验），用于已安装模式。
func Load(path string) (*Config, error) {
	cfg, err := load(path)
	if err != nil {
		return nil, err
	}
	if cfg.Database.Name == "" {
		return nil, fmt.Errorf("配置项 database.name 不能为空")
	}
	if cfg.JWT.Secret == "" {
		return nil, fmt.Errorf("配置项 jwt.secret 不能为空")
	}
	return cfg, nil
}

// LoadBootstrap 读取配置但不校验，用于未安装引导模式（允许无数据库配置启动）。
func LoadBootstrap(path string) *Config {
	cfg, _ := load(path)
	return cfg
}

func load(path string) (*Config, error) {
	loadEnvFile()
	cfg := defaults()

	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}

	applyEnv(cfg)

	if cfg.JWT.ExpireHours <= 0 {
		cfg.JWT.ExpireHours = 24
	}
	if cfg.JWT.RefreshHours <= 0 {
		cfg.JWT.RefreshHours = 168
	}
	if cfg.Server.Port <= 0 {
		cfg.Server.Port = 8080
	}
	return cfg, nil
}

// cleanEnvValue 去除环境变量值两端可能被 systemd/旧版写入残留的引号。
func cleanEnvValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
		v = strings.Trim(v, "\"'")
	}
	return v
}

// getEnv 读取无前缀环境变量（安装引导写入的 .env 字段）。
func getEnv(key string) string { return cleanEnvValue(os.Getenv(key)) }

// applyEnv 用环境变量覆盖配置，MUSIC_* 前缀优先级最高。
func applyEnv(cfg *Config) {
	// 无前缀（.env / systemd EnvironmentFile）
	if v := getEnv("SERVER_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Server.Port = n
		}
	}
	if v := getEnv("SERVER_MODE"); v != "" {
		cfg.Server.Mode = v
	}
	if v := getEnv("DB_HOST"); v != "" {
		cfg.Database.Host = v
	}
	if v := getEnv("DB_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Database.Port = n
		}
	}
	if v, ok := os.LookupEnv("DB_USER"); ok && v != "" {
		cfg.Database.User = cleanEnvValue(v)
	}
	if v, ok := os.LookupEnv("DB_PASSWORD"); ok {
		cfg.Database.Password = cleanEnvValue(v)
	}
	if v := getEnv("DB_NAME"); v != "" {
		cfg.Database.Name = v
	}
	if v := getEnv("JWT_SECRET"); v != "" {
		cfg.JWT.Secret = v
	}
	if v := getEnv("ADMIN_USER"); v != "" {
		cfg.Admin.DefaultUsername = v
	}
	if v := getEnv("ADMIN_PASSWORD"); v != "" {
		cfg.Admin.DefaultPassword = v
	}
	cfg.Extra.ServiceName = getEnv("SERVICE_NAME")
	cfg.Extra.SiteName = getEnv("SITE_NAME")

	// MUSIC_* 前缀（旧版容器化部署，优先级最高）
	if v := cleanEnvValue(os.Getenv("MUSIC_SERVER_PORT")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Server.Port = n
		}
	}
	if v := cleanEnvValue(os.Getenv("MUSIC_DB_HOST")); v != "" {
		cfg.Database.Host = v
	}
	if v := cleanEnvValue(os.Getenv("MUSIC_DB_PORT")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Database.Port = n
		}
	}
	if v := cleanEnvValue(os.Getenv("MUSIC_DB_USER")); v != "" {
		cfg.Database.User = v
	}
	if v, ok := os.LookupEnv("MUSIC_DB_PASSWORD"); ok {
		cfg.Database.Password = cleanEnvValue(v)
	}
	if v := cleanEnvValue(os.Getenv("MUSIC_DB_NAME")); v != "" {
		cfg.Database.Name = v
	}
	if v := cleanEnvValue(os.Getenv("MUSIC_JWT_SECRET")); v != "" {
		cfg.JWT.Secret = v
	}
}
