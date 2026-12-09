/**
 * 在线更新接口（从 GitHub Releases 获取最新构建包）
 */
import request from '@/utils/http'

/** GitHub Release 版本信息 */
export interface ReleaseInfo {
  tag_name: string
  name: string
  body: string
  published_at: string
  asset_url: string
  asset_name: string
  has_asset: boolean
}

/** 检查最新版本 */
export function checkUpdate() {
  return request.get<ReleaseInfo>({ url: '/api/update/check' })
}

/** 执行更新（下载并替换二进制与 web/，随后自动重启） */
export function runUpdate(params: { url?: string; serviceName?: string }) {
  return request.post<{ replaced: string[]; service: string; restart: string }>({
    url: '/api/update/run',
    params
  })
}
