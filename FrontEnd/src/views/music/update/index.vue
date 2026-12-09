<!-- 在线更新：照搬参考项目「版本更新」卡片结构，数据源改为 GitHub Releases -->
<template>
  <div>
    <ElCard class="art-card-sm mb-5">
      <template #header>
        <div class="flex-cb">
          <span class="font-semibold">版本更新</span>
          <div class="flex items-center gap-2">
            <ElButton size="small" @click="checkVersion" :loading="versionLoading">
              <ArtSvgIcon icon="ri:refresh-line" class="mr-1" />
              检查更新
            </ElButton>
            <ElButton size="small" type="warning" @click="showUpdateDialog(true)" :loading="versionLoading">
              <ArtSvgIcon icon="ri:restart-line" class="mr-1" />
              重装当前版本
            </ElButton>
          </div>
        </div>
      </template>

      <div v-if="!latestVersion" class="text-center py-12 text-g-500">
        <ArtSvgIcon icon="ri:download-cloud-2-line" class="text-4xl mb-3 block" />
        点击检查更新
      </div>
      <div v-else-if="hasUpdate" class="flex items-center justify-between p-4 rounded-lg bg-orange-50 border border-orange-200">
        <div class="flex items-center gap-3">
          <ArtSvgIcon icon="ri:information-fill" class="text-2xl text-orange-500" />
          <div>
            <div class="font-semibold text-orange-700 mb-1">发现新版本 {{ latestVersion.tag_name }}</div>
            <div class="text-sm text-g-600">发布时间: {{ latestVersion.published_at }}</div>
          </div>
        </div>
        <div class="flex gap-2">
          <ElButton @click="showUpdateDialog(false)">查看详情</ElButton>
        </div>
      </div>
      <div v-else class="flex items-center justify-center gap-3 p-4 rounded-lg bg-green-50">
        <ArtSvgIcon icon="ri:checkbox-circle-fill" class="text-2xl text-green-500" />
        <span class="text-green-700 font-medium">已是最新版本 {{ latestVersion.tag_name }}</span>
      </div>
    </ElCard>

    <ElAlert
      title="更新说明"
      type="info"
      :closable="false"
      show-icon
    >
      更新将从 GitHub 下载最新构建包，自动替换后端程序与前端页面并重启服务；配置、数据库与上传文件不会丢失。更新期间请勿关闭页面。
    </ElAlert>

    <!-- 更新详情弹窗 -->
    <ElDialog v-model="updateDialogVisible" title="版本更新" width="600px">
      <div v-if="latestVersion" class="space-y-4">
        <div class="p-4 rounded-lg bg-theme/5">
          <div class="flex justify-between items-center mb-3">
            <span class="text-lg font-semibold">版本 {{ latestVersion.tag_name }}</span>
            <ElTag type="success">最新版本</ElTag>
          </div>
          <div class="text-sm text-g-600">
            <div class="mb-2">发布时间: {{ latestVersion.published_at }}</div>
            <div>构建包: {{ latestVersion.asset_name || '无可用构建包' }}</div>
          </div>
        </div>

        <div>
          <h4 class="font-semibold mb-2">更新内容</h4>
          <div class="p-3 rounded-lg bg-g-50 text-sm text-g-700 whitespace-pre-wrap">{{ latestVersion.body || '暂无更新说明' }}</div>
        </div>

        <div class="space-y-2">
          <div v-if="updating" class="space-y-3">
            <div class="flex items-center justify-between text-sm">
              <span class="text-g-600">{{ updateStatusText }}</span>
              <span class="text-theme font-medium">{{ updateProgress }}%</span>
            </div>
            <ElProgress :percentage="updateProgress" :stroke-width="8" :show-text="false" />
            <div class="update-log-box" style="background:#1a1a1a;color:#e0e0e0;font-family:monospace;font-size:12px;padding:10px;border-radius:6px;height:200px;overflow-y:auto;line-height:1.6;">
              <div v-for="(log, i) in updateLogs" :key="i">{{ log }}</div>
              <div v-if="!updateLogs.length" style="color:#666">等待输出...</div>
            </div>
            <div class="text-xs text-orange-600">
              更新处理中，请勿关闭当前页面或重复点击更新按钮
            </div>
          </div>

          <ElButton
            v-if="latestVersion.has_asset"
            type="primary"
            class="w-full"
            @click="handleAutoUpdate"
            :loading="updating"
            :disabled="updating"
          >
            <ArtSvgIcon icon="ri:download-cloud-line" class="mr-1" />
            {{ updateButtonText }}
          </ElButton>
          <ElAlert v-else title="该版本暂无 linux-amd64 构建包" type="warning" :closable="false" show-icon />
        </div>
      </div>
    </ElDialog>
  </div>
</template>

<script setup lang="ts">
  import { computed, onMounted, ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import ArtSvgIcon from '@/components/core/base/art-svg-icon/index.vue'
  import { checkUpdate, runUpdate, type ReleaseInfo } from '@/api/update'

  defineOptions({ name: 'MusicUpdate' })

  const currentVersion = ref(`v${__APP_VERSION__ || '1.0.0'}`)
  const latestVersion = ref<ReleaseInfo | null>(null)
  const versionLoading = ref(false)
  const updateDialogVisible = ref(false)
  const updating = ref(false)
  const updateProgress = ref(0)
  const updateStatusText = ref('')
  const updateLogs = ref<string[]>([])
  const reinstallMode = ref(false)

  const updateButtonText = computed(() => {
    if (!updating.value) return reinstallMode.value ? '立即重装' : '立即更新'
    if (updateProgress.value >= 90) return '重启中...'
    if (updateProgress.value >= 35) return '替换中...'
    return '下载中...'
  })

  const hasUpdate = computed(() => {
    if (!latestVersion.value) return false
    return compareVersion(latestVersion.value.tag_name, currentVersion.value) > 0
  })

  function compareVersion(a: string, b: string): number {
    const pa = String(a || '').replace(/^v/i, '').split(/[.-]/).map((n) => parseInt(n, 10) || 0)
    const pb = String(b || '').replace(/^v/i, '').split(/[.-]/).map((n) => parseInt(n, 10) || 0)
    for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
      const d = (pa[i] || 0) - (pb[i] || 0)
      if (d !== 0) return d > 0 ? 1 : -1
    }
    return 0
  }

  const pushLog = (msg: string) => {
    updateLogs.value.push(`[${new Date().toLocaleTimeString()}] ${msg}`)
  }

  const checkVersion = async () => {
    versionLoading.value = true
    try {
      const data = await checkUpdate()
      latestVersion.value = data
      if (hasUpdate.value) {
        ElMessage.warning(`有新版本 ${data.tag_name}，可点击「查看详情」`)
      } else {
        ElMessage.success(`已是最新（版本 ${data.tag_name}）`)
      }
    } catch {
      // 错误提示由请求层统一处理
    } finally {
      versionLoading.value = false
    }
  }

  const showUpdateDialog = (reinstall: boolean) => {
    reinstallMode.value = reinstall
    if (!latestVersion.value && !reinstall) {
      checkVersion().then(() => { updateDialogVisible.value = true })
      return
    }
    updateDialogVisible.value = true
  }

  const handleAutoUpdate = async () => {
    if (!latestVersion.value) return
    updating.value = true
    updateProgress.value = 0
    updateLogs.value = []
    try {
      pushLog('提交更新任务...')
      updateStatusText.value = '正在下载构建包...'
      updateProgress.value = 20
      await runUpdate({})
      pushLog('构建包下载并替换完成')
      updateStatusText.value = '正在重启服务...'
      updateProgress.value = 95
      pushLog('等待服务重启，页面即将重新加载')
      updateProgress.value = 100
      ElMessage.success('更新完成，服务正在重启，请稍候刷新页面')
      // 等待服务重启后刷新
      let wasDown = false
      let retries = 0
      const poll = setInterval(async () => {
        try {
          const res = await fetch('/api/health')
          if (wasDown && res.ok) {
            clearInterval(poll)
            window.location.reload()
          }
          retries++
          if (retries > 90) {
            clearInterval(poll)
            ElMessage.warning('重启较慢，请手动刷新页面')
          }
        } catch {
          wasDown = true
        }
      }, 2000)
    } catch (e: any) {
      pushLog(`更新失败：${e?.message || '未知错误'}`)
      ElMessage.error(e?.message || '更新失败')
    } finally {
      updating.value = false
    }
  }

  onMounted(checkVersion)
</script>
