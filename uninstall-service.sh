#!/bin/bash
# AR-musicAPI systemd 服务卸载脚本
# 使用方法：bash uninstall-service.sh [服务名]
# 示例：bash uninstall-service.sh ar-musicapi

SERVICE_NAME=${1:-ar-musicapi}

echo "服务名称: $SERVICE_NAME"

# 检查服务是否存在
if [ ! -f "/etc/systemd/system/${SERVICE_NAME}.service" ]; then
    echo "提示: 未找到 /etc/systemd/system/${SERVICE_NAME}.service，跳过"
    exit 0
fi

# 停止服务
systemctl stop "$SERVICE_NAME" 2>/dev/null
# 禁用开机自启
systemctl disable "$SERVICE_NAME" 2>/dev/null
# 删除 unit 文件
rm -f "/etc/systemd/system/${SERVICE_NAME}.service"
# 重载 systemd 配置
systemctl daemon-reload
# 清理失败状态
systemctl reset-failed 2>/dev/null

echo ""
echo "服务卸载完成！"
echo "校验: systemctl status $SERVICE_NAME（应提示 Unit could not be found）"
