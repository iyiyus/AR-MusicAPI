# AR-MusicAPI 部署（安装向导 · 解压即用）

部署包解压后结构如下（二进制在根目录，前端在 `web/`）：

```
/www/wwwroot/api.iosk.cn/
├── ar-musicapi   ← 后端二进制
├── web/          ← 前端静态文件（index.html、assets/）
├── install-service.sh
└── uninstall-service.sh
```

程序首次启动会检测同目录的 `install.lock`。**没有 lock 文件时仅开放安装接口**，访问域名会自动跳到安装向导；向导里填数据库、建管理员、写 `.env`、注册 systemd 服务，全部完成后写入 `install.lock` 并重启，之后才开放完整功能。

> MySQL 5.7+ 即可，无需升级到 8.0。

---

## 1. 上传并解压

宝塔 → 文件 → 进入站点目录（如 `/www/wwwroot/api.iosk.cn/`）→ 上传构建包 → 解压，确认 `ar-musicapi`、`web/` 都在根目录。

## 2. 建数据库

宝塔 → 数据库 → 添加数据库：

| 项 | 值 |
| --- | --- |
| 库名 | 如 `music_admin` |
| 用户名 | 如 `music_admin` |
| 字符集 | `utf8mb4` / `utf8mb4_unicode_ci` |

记下数据库密码。**不用手动导表**——安装向导会自动建表。

## 3. 建站点 + Nginx 反代

网站 → 添加站点，根目录指向 `web` 这一层，PHP 版本选「纯静态」。

站点设置 → 配置文件 → 全选替换成下面这段（域名、路径按实际改）：

```nginx
server
{
    listen 80;
    listen [::]:80;
    server_name api.iosk.cn;

    root /www/wwwroot/api.iosk.cn/web;
    index index.html;

    #CERT-APPLY-CHECK--START
    include /www/server/panel/vhost/nginx/well-known/api.iosk.cn.conf;
    #CERT-APPLY-CHECK--END

    include /www/server/panel/vhost/nginx/extension/api.iosk.cn/*.conf;

    #SSL-START SSL相关配置，请勿删除或修改下一行带注释的404规则
    #error_page 404/404.html;
    #SSL-END

    #ERROR-PAGE-START
    error_page 404 /404.html;
    #ERROR-PAGE-END

    #REWRITE-START
    include /www/server/panel/vhost/rewrite/api.iosk.cn.conf;
    #REWRITE-END

    client_max_body_size 10m;

    # 前端：找不到文件时回落到 index.html
    location / {
        try_files $uri $uri/ /index.html;
    }

    # 后端接口
    location ^~ /api/ {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_connect_timeout 15s;
        proxy_send_timeout 60s;
        proxy_read_timeout 60s;
    }

    # 后端上传的站点图标
    location ^~ /uploads/ {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        expires 7d;
    }

    # 禁止访问的敏感文件（含 .env / install.lock）
    location ~* (\.user.ini|\.htaccess|\.htpasswd|\.env.*|install\.lock|\.project|\.bashrc|\.DS_Store|composer\.json|package(-lock)?\.json|yarn\.lock|pnpm-lock\.yaml|\.swp|\.bak(up)?|\.old|\.tmp|\.log|\.sql(\.gz)?|go\.mod|go\.sum|\.git.*)$
    {
        return 404;
    }

    location ~ \.well-known{
        allow all;
    }

    location ~ .*\.(gif|jpg|jpeg|png|bmp|swf)$
    {
        expires      30d;
        error_log /dev/null;
        access_log /dev/null;
    }

    location ~ .*\.(js|css)?$
    {
        expires      12h;
        error_log /dev/null;
        access_log /dev/null;
    }
    access_log  /www/wwwlogs/api.iosk.cn.log;
    error_log  /www/wwwlogs/api.iosk.cn.error.log;
}
```

保存后点「重载配置」。开 HTTPS 后同样保留 `#SSL-START` 区域让面板自动写证书。

## 4. 启动后端（进入安装模式）

先手动启动一次后端，让它以「安装模式」运行（此时只开放 `/api/install/*`）：

```bash
cd /www/wwwroot/api.iosk.cn
chmod +x ar-musicapi
./ar-musicapi &
```

> 这一步只是临时拉起进程用于安装。安装向导会自动注册 systemd 服务接管；若你已用宝塔「进程守护管理器」启动，可跳过手动启动。

## 5. 访问域名，走安装向导

浏览器打开 `https://api.iosk.cn/`，会自动跳转到 `/#/install`：

1. **许可协议** — 勾选同意
2. **环境检测** — 确认各项就绪（在线更新组件依赖 GitHub 可达）
3. **系统配置** — 分三个标签页：
   - 数据库配置：主机 `127.0.0.1`、端口 `3306`、用户名、密码、库名，点「测试连接」
   - 应用配置：服务端口（如 `8080`，需与 Nginx `proxy_pass` 一致）、systemd 服务名（如 `ar-musicapi`）、网站名称、JWT 密钥（留空自动生成）
   - 管理员账号：账号、密码、邮箱（可选）
4. **注册服务** — 点「注册 systemd 服务」（需 root 权限；失败可跳过，手动执行 `bash install-service.sh /www/wwwroot/api.iosk.cn ar-musicapi`），成功后点「立即部署」
5. **安装完成** — 自动建表、建管理员、写 `.env`、写 `install.lock`、重启服务；保存好账号密码，点「进入管理面板」

安装向导做了什么（对应 `install.lock` 出现）：

- 自动执行建表 SQL（admins / cookies / api_logs / settings），**不用手动导表**
- 创建管理员账号（bcrypt 加密）
- 写入站点名称、服务名到 `settings` 表
- 在同目录生成 `.env`（DB_* / SERVER_PORT / JWT_SECRET / ADMIN_* / SITE_NAME / SERVICE_NAME）
- 写入 `install.lock`，程序重启后加载 `.env` 并提供完整服务

## 6. 登录后台

- 首页（公开搜歌）：`https://api.iosk.cn/`
- 后台：`https://api.iosk.cn/#/dashboard`
- 账号：安装向导第 3 步填写的管理员账号密码

登录后建议：

1. 系统设置 → 改密码、填站点名称、上传站点图标
2. Cookie 池 → 按音源粘贴登录 Cookie（QQ 要绿钻才有播放直链）
3. 搜一首歌，确认能播放

---

## 在线更新

后台左侧菜单「在线更新」→「检查更新」，程序会请求 GitHub Releases 最新版：

- 有新版时点「查看详情」→「立即更新」
- 后端从 GitHub 下载 `ar-musicapi-linux-amd64.zip`，解压后只替换 `ar-musicapi` 二进制和 `web/` 目录
- `.env`、`install.lock`、`config.json`、`uploads/` 一律保留
- 更新完成后 `systemctl restart <服务名>`，systemd 自动拉起，页面自动刷新

> 在线更新依赖服务器能访问 GitHub。网络不通时可手动更新：下载 Release 包，覆盖 `ar-musicapi` 与 `web/`，再 `systemctl restart ar-musicapi`。

---

## 配置优先级

配置来源优先级（高 → 低）：

1. 环境变量（`MUSIC_*` 与无前缀的 `SERVER_PORT` / `DB_*` / `JWT_SECRET` 等）
2. `.env` 文件（安装向导生成，与二进制同目录）
3. `config.json`（旧版部署兼容）
4. 内置默认值

改端口只需在安装向导「服务端口」填新值（如 `8081`），并同步修改 Nginx 里的两处 `proxy_pass http://127.0.0.1:8081;`，再重载 Nginx。

## 出问题只看这几条

| 现象 | 原因 |
| --- | --- |
| 打开域名跳到安装向导 | 正常：缺少 `install.lock`，说明还没部署完 |
| 502 Bad Gateway | 后端进程没启动，先 `curl 127.0.0.1:8080/api/health` |
| 页面白屏 | 站点根目录填成了站点根，应填 `web` 那一层 |
| 安装向导测试连接失败 | 数据库账号密码/库名不对，或 MySQL 未授权远程 localhost 访问 |
| 端口改了接口 502 | Nginx `proxy_pass` 端口没同步改，或忘了重载 |
| systemd 注册失败 | 需 root 权限，改用 `bash install-service.sh <目录> <服务名>` |
| 在线更新失败 | 服务器无法访问 GitHub，改用手动更新 |
