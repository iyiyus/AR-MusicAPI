<!-- Cookie 池管理 -->
<template>
  <div class="art-full-height">
    <!-- 搜索栏 -->
    <ArtSearchBar
      v-model="searchForm"
      :items="searchItems"
      @search="handleSearch"
      @reset="resetSearchParams"
    />

    <ElCard class="art-table-card">
      <!-- 表格头部 -->
      <ArtTableHeader v-model:columns="columnChecks" :loading="loading" @refresh="refreshData">
        <template #left>
          <ElSpace wrap>
            <ElButton type="primary" @click="openQRSignIn" v-ripple>扫码登录</ElButton>
            <ElButton @click="openAdd" v-ripple>新增 Cookie</ElButton>
            <ElButton
              type="success"
              plain
              :disabled="!selectedRows.length"
              @click="batchRefresh"
              v-ripple
            >
              续期选中
            </ElButton>
            <ElButton :disabled="!selectedRows.length" @click="batchToggle" v-ripple>
              启用 / 禁用
            </ElButton>
            <ElButton :disabled="!selectedRows.length" @click="batchReset" v-ripple>
              重置计数
            </ElButton>
            <ElButton
              type="danger"
              plain
              :disabled="!selectedRows.length"
              @click="batchDelete"
              v-ripple
            >
              批量删除
            </ElButton>
          </ElSpace>
        </template>
      </ArtTableHeader>

      <!-- 表格 -->
      <ArtTable
        :loading="loading"
        :data="data"
        :columns="columns"
        :pagination="pagination"
        row-key="id"
        empty-text="暂无 Cookie，点击左上角新增"
        @selection-change="handleSelectionChange"
        @pagination:size-change="handleSizeChange"
        @pagination:current-change="handleCurrentChange"
      />
    </ElCard>

    <!-- 新增 / 编辑 -->
    <ElDialog
      v-model="dialogVisible"
      :title="dialogType === 'add' ? '新增 Cookie' : '编辑 Cookie'"
      width="640px"
      destroy-on-close
    >
      <ElForm :model="form" label-width="90px">
        <ElFormItem label="音乐源" required>
          <ElSelect v-model="form.source" style="width: 100%" placeholder="请选择音乐源">
            <ElOption
              v-for="(label, key) in SOURCE_LABELS"
              :key="key"
              :label="label"
              :value="key"
            />
          </ElSelect>
        </ElFormItem>

        <ElFormItem label="备注">
          <ElInput v-model="form.remark" placeholder="如：主账号 / 备用账号" maxlength="100" />
        </ElFormItem>

        <ElFormItem label="Cookie" required>
          <ElInput
            v-model="form.cookie"
            type="textarea"
            :rows="dialogType === 'add' ? 8 : 5"
            :placeholder="
              dialogType === 'add'
                ? '粘贴完整的 Cookie；支持批量，每行一条'
                : '修改该条 Cookie 内容'
            "
          />
        </ElFormItem>

        <ElFormItem v-if="dialogType === 'edit'" label="状态">
          <ElSwitch v-model="form.enabled" />
        </ElFormItem>

        <ElAlert
          v-if="dialogType === 'add'"
          type="info"
          :closable="false"
          show-icon
          title="获取方式"
          description="推荐使用「扫码登录」自动获取含续期令牌的完整 Cookie；也可登录对应音乐网站后按 F12，在 Network 中复制请求头里完整的 Cookie 值。QQ 音乐需含 refresh_key / psrf_qqrefresh_token，酷狗需含 t / token，才能自动续期。"
        />
      </ElForm>

      <template #footer>
        <ElButton @click="dialogVisible = false">取消</ElButton>
        <ElButton type="primary" :loading="saving" @click="submit">保存</ElButton>
      </template>
    </ElDialog>

    <!-- 扫码登录 -->
    <ElDialog
      v-model="qrDialogVisible"
      title="扫码登录（自动续期）"
      width="480px"
      destroy-on-close
      @closed="stopQRPoll"
    >
      <ElForm label-width="80px">
        <ElFormItem label="音乐源">
          <ElRadioGroup v-model="qrSource" :disabled="qrLoading">
            <ElRadio value="qqmusic">QQ音乐</ElRadio>
            <ElRadio value="wyy">网易云音乐</ElRadio>
          </ElRadioGroup>
        </ElFormItem>
      </ElForm>

      <div class="qr-preview">
        <img v-if="qrSession?.image" :src="qrSession.image" alt="登录二维码" class="qr-image" />
        <QrcodeVue
          v-else-if="qrSession?.url"
          :value="qrSession.url"
          :size="180"
          level="M"
          background="#ffffff"
          foreground="#000000"
          class="qr-image"
        />
        <div v-else class="qr-placeholder">点击「生成二维码」后使用手机扫码登录</div>
      </div>

      <ElAlert
        v-if="qrStatusText"
        :type="qrStatusType"
        :closable="false"
        show-icon
        :title="qrStatusText"
        class="mb-3"
      />

      <ElAlert
        type="info"
        :closable="false"
        show-icon
        title="说明"
        description="扫码登录会把续期令牌一并写入 Cookie 池，后台按设置自动续期；酷狗暂不支持扫码，请粘贴包含 t、token 的完整 Cookie，同样支持 token 自动续期。"
      />

      <template #footer>
        <ElButton @click="qrDialogVisible = false">关闭</ElButton>
        <ElButton type="primary" :loading="qrLoading" @click="startQR">
          {{ qrSession ? '刷新二维码' : '生成二维码' }}
        </ElButton>
      </template>
    </ElDialog>
  </div>
</template>

<style scoped>
  .qr-preview {
    display: flex;
    align-items: center;
    justify-content: center;
    min-height: 200px;
    margin-bottom: 16px;
  }

  .qr-image {
    width: 180px;
    height: 180px;
    background: #fff;
    border: 1px solid var(--el-border-color);
    border-radius: 6px;
    padding: 6px;
    box-sizing: border-box;
  }

  .qr-placeholder {
    color: var(--el-text-color-secondary);
    font-size: 13px;
  }
</style>

<script setup lang="ts">
  import { h, onUnmounted, ref } from 'vue'
  import QrcodeVue from 'qrcode.vue'
  import { ElButton, ElMessage, ElMessageBox, ElSwitch, ElTag } from 'element-plus'
  import { useTable } from '@/hooks/core/useTable'
  import {
    addCookies,
    deleteCookies,
    fetchCookieList,
    pollQRSignIn,
    refreshCookies,
    resetCookies,
    startQRSignIn,
    toggleCookies,
    updateCookie,
    type CookieItem,
    type CookieRefreshResult,
    type QRSignInSession
  } from '@/api/music'
  import {
    SOURCE_COLORS,
    SOURCE_LABELS,
    copyText,
    formatTime,
    sourceName,
    truncate
  } from '@/utils/music-format'

  defineOptions({ name: 'MusicCookie' })

  type CookieSearchParams = {
    source?: string
    status?: string
    keyword?: string
  }

  const searchForm = ref<CookieSearchParams>({
    source: '',
    status: '',
    keyword: ''
  })

  const searchItems = computed(() => [
    {
      label: '音乐源',
      key: 'source',
      type: 'select',
      props: {
        placeholder: '全部音源',
        clearable: true,
        options: Object.entries(SOURCE_LABELS).map(([value, label]) => ({ label, value }))
      }
    },
    {
      label: '状态',
      key: 'status',
      type: 'select',
      props: {
        placeholder: '全部状态',
        clearable: true,
        options: [
          { label: '已启用', value: '1' },
          { label: '已禁用', value: '0' }
        ]
      }
    },
    {
      label: '关键词',
      key: 'keyword',
      type: 'input',
      props: { placeholder: '备注或 Cookie 内容', clearable: true }
    }
  ])

  const selectedRows = ref<CookieItem[]>([])

  const {
    columns,
    columnChecks,
    data,
    loading,
    pagination,
    getData,
    replaceSearchParams,
    resetSearchParams,
    handleSizeChange,
    handleCurrentChange,
    refreshData
  } = useTable({
    core: {
      apiFn: fetchCookieList,
      apiParams: { current: 1, size: 10, ...searchForm.value },
      columnsFactory: () => [
        { type: 'selection' },
        { prop: 'id', label: 'ID', width: 80 },
        {
          prop: 'source',
          label: '音乐源',
          width: 110,
          formatter: (row: CookieItem) =>
            h(
              ElTag,
              { size: 'small', effect: 'plain', style: { color: SOURCE_COLORS[row.source] } },
              () => sourceName(row.source)
            )
        },
        {
          prop: 'login_method',
          label: '登录方式',
          width: 100,
          formatter: (row: CookieItem) =>
            h(
              ElTag,
              {
                size: 'small',
                effect: 'plain',
                type: row.login_method === 'qr' ? 'success' : 'info'
              },
              () => (row.login_method === 'qr' ? '扫码登录' : 'cookie登录')
            )
        },
        {
          prop: 'cookie',
          label: 'Cookie',
          minWidth: 300,
          formatter: (row: CookieItem) =>
            h('div', { class: 'flex items-center gap-2' }, [
              h('span', { class: 'font-mono text-xs break-all' }, truncate(row.cookie, 70)),
              h(
                ElButton,
                {
                  link: true,
                  type: 'primary',
                  size: 'small',
                  onClick: () => copyCookie(row)
                },
                () => '复制'
              )
            ])
        },
        {
          prop: 'remark',
          label: '备注',
          minWidth: 130,
          showOverflowTooltip: true,
          formatter: (row: CookieItem) => row.remark || '-'
        },
        {
          prop: 'status',
          label: '状态',
          width: 80,
          formatter: (row: CookieItem) =>
            h(ElSwitch, {
              modelValue: row.status === 1,
              size: 'small',
              'onUpdate:modelValue': (value: string | number | boolean) =>
                toggleRow(row, Boolean(value))
            })
        },
        {
          prop: 'fail_count',
          label: '失败 / 调用',
          width: 120,
          formatter: (row: CookieItem) =>
            h('span', [
              h('span', { class: row.fail_count > 0 ? 'text-error' : '' }, String(row.fail_count)),
              h('span', { class: 'text-g-500' }, ` / ${row.call_count}`)
            ])
        },
        {
          prop: 'last_used',
          label: '最后使用',
          width: 170,
          formatter: (row: CookieItem) => formatTime(row.last_used)
        },
        {
          prop: 'refresh_at',
          label: '自动续期',
          width: 180,
          formatter: (row: CookieItem) =>
            h('div', { class: 'flex flex-col gap-0.5' }, [
              h(
                'span',
                { class: 'text-xs' },
                row.refresh_count > 0
                  ? `已续期 ${row.refresh_count} 次 · ${formatTime(row.refresh_at)}`
                  : '未续期'
              ),
              row.refresh_error
                ? h(
                    'span',
                    {
                      class: 'text-xs text-error truncate',
                      title: row.refresh_error
                    },
                    truncate(row.refresh_error, 26)
                  )
                : null
            ])
        },
        {
          prop: 'operation',
          label: '操作',
          width: 260,
          fixed: 'right',
          formatter: (row: CookieItem) =>
            h('div', { class: 'inline-flex items-center gap-1.5' }, [
              h(
                ElButton,
                { type: 'primary', plain: true, size: 'small', onClick: () => openEdit(row) },
                () => '编辑'
              ),
              h(
                ElButton,
                { type: 'success', plain: true, size: 'small', onClick: () => refreshOne(row) },
                () => '续期'
              ),
              h(ElButton, { size: 'small', onClick: () => resetOne(row) }, () => '重置'),
              h(
                ElButton,
                { type: 'danger', plain: true, size: 'small', onClick: () => removeOne(row) },
                () => '删除'
              )
            ])
        }
      ]
    }
  })

  /**
   * 搜索
   */
  const handleSearch = (params: CookieSearchParams) => {
    replaceSearchParams(params)
    getData()
  }

  /**
   * 选中行
   */
  const handleSelectionChange = (rows: CookieItem[]) => {
    selectedRows.value = rows
  }

  // ---- 弹窗 ----
  const dialogVisible = ref(false)
  const dialogType = ref<'add' | 'edit'>('add')
  const saving = ref(false)
  const form = ref({
    id: 0,
    source: 'qqmusic',
    remark: '',
    cookie: '',
    enabled: true
  })

  const openAdd = () => {
    dialogType.value = 'add'
    form.value = { id: 0, source: 'qqmusic', remark: '', cookie: '', enabled: true }
    dialogVisible.value = true
  }

  const openEdit = (row: CookieItem) => {
    dialogType.value = 'edit'
    form.value = {
      id: row.id,
      source: row.source,
      remark: row.remark,
      cookie: row.cookie,
      enabled: row.status === 1
    }
    dialogVisible.value = true
  }

  const submit = async () => {
    if (!form.value.source) {
      ElMessage.warning('请选择音乐源')
      return
    }
    if (!form.value.cookie.trim()) {
      ElMessage.warning('请填写 Cookie 内容')
      return
    }

    saving.value = true
    try {
      if (dialogType.value === 'add') {
        const cookies = form.value.cookie
          .split('\n')
          .map((line) => line.trim())
          .filter(Boolean)
        await addCookies({
          source: form.value.source,
          remark: form.value.remark,
          cookies
        })
      } else {
        await updateCookie({
          id: form.value.id,
          source: form.value.source,
          cookie: form.value.cookie.trim(),
          remark: form.value.remark,
          status: form.value.enabled ? 1 : 0
        })
      }
      dialogVisible.value = false
      refreshData()
    } catch {
      // 错误提示由请求层统一处理
    } finally {
      saving.value = false
    }
  }

  // ---- 行操作 ----
  const toggleRow = async (row: CookieItem, enabled: boolean) => {
    try {
      await updateCookie({
        id: row.id,
        source: row.source,
        cookie: row.cookie,
        remark: row.remark,
        status: enabled ? 1 : 0
      })
      refreshData()
    } catch {
      refreshData()
    }
  }

  const resetOne = async (row: CookieItem) => {
    await resetCookies([row.id])
    refreshData()
  }

  const removeOne = async (row: CookieItem) => {
    try {
      await ElMessageBox.confirm('确定删除这条 Cookie 吗？', '删除确认', { type: 'warning' })
    } catch {
      return
    }
    await deleteCookies([row.id])
    refreshData()
  }

  const copyCookie = async (row: CookieItem) => {
    const ok = await copyText(row.cookie)
    ElMessage[ok ? 'success' : 'error'](ok ? '已复制到剪贴板' : '复制失败')
  }

  // ---- 批量操作 ----
  const batchToggle = async () => {
    await toggleCookies(selectedRows.value.map((item) => item.id))
    refreshData()
  }

  const batchReset = async () => {
    await resetCookies(selectedRows.value.map((item) => item.id))
    refreshData()
  }

  const batchDelete = async () => {
    try {
      await ElMessageBox.confirm(
        `确定删除选中的 ${selectedRows.value.length} 条 Cookie 吗？`,
        '批量删除',
        { type: 'warning' }
      )
    } catch {
      return
    }
    await deleteCookies(selectedRows.value.map((item) => item.id))
    refreshData()
  }

  // ---- 手动续期 ----
  const showRefreshResult = (results: CookieRefreshResult[]) => {
    const okCount = results.filter((item) => item.ok).length
    const failed = results.filter((item) => !item.ok)
    if (!failed.length) {
      ElMessage.success(`续期成功 ${okCount} 条`)
    } else {
      ElMessage.warning(`续期成功 ${okCount} 条，失败 ${failed.length} 条：${failed[0].msg}`)
    }
  }

  const refreshOne = async (row: CookieItem) => {
    try {
      const res = await refreshCookies([row.id])
      showRefreshResult(res.results)
    } catch {
      // 错误提示由请求层统一处理
    }
    refreshData()
  }

  const batchRefresh = async () => {
    const ids = selectedRows.value.map((item) => item.id)
    if (!ids.length) return
    try {
      const res = await refreshCookies(ids)
      showRefreshResult(res.results)
    } catch {
      // 错误提示由请求层统一处理
    }
    refreshData()
  }

  // ---- 扫码登录 ----
  const qrDialogVisible = ref(false)
  const qrSource = ref<'qqmusic' | 'wyy'>('qqmusic')
  const qrLoading = ref(false)
  const qrSession = ref<QRSignInSession | null>(null)
  const qrStatusText = ref('')
  const qrStatusType = ref<'info' | 'success' | 'warning' | 'error'>('info')
  let qrTimer: ReturnType<typeof setInterval> | null = null
  let qrPolling = false

  const stopQRPoll = () => {
    if (qrTimer !== null) {
      clearInterval(qrTimer)
      qrTimer = null
    }
    qrPolling = false
  }

  onUnmounted(stopQRPoll)

  const openQRSignIn = () => {
    stopQRPoll()
    qrSession.value = null
    qrStatusText.value = ''
    qrStatusType.value = 'info'
    qrDialogVisible.value = true
  }

  const startQR = async () => {
    stopQRPoll()
    qrSession.value = null
    qrLoading.value = true
    qrStatusText.value = '正在生成二维码...'
    qrStatusType.value = 'info'
    try {
      const session = await startQRSignIn(qrSource.value)
      qrSession.value = session
      qrStatusText.value =
        session.source === 'qqmusic'
          ? '请使用手机 QQ 扫码登录 QQ 音乐'
          : '请使用网易云音乐 App 扫码登录'
      qrStatusType.value = 'info'

      let ticks = 0
      qrTimer = setInterval(async () => {
        if (qrPolling) return
        qrPolling = true
        try {
          const res = await pollQRSignIn(session.session_id)
          if (res.status === 'confirmed') {
            stopQRPoll()
            qrStatusText.value = '登录成功，含续期令牌的 Cookie 已写入 Cookie 池'
            qrStatusType.value = 'success'
            ElMessage.success('扫码登录成功，Cookie 已保存')
            qrDialogVisible.value = false
            refreshData()
            return
          }
          if (res.status === 'scanned') {
            qrStatusText.value = '已扫码，请在手机上确认登录'
            qrStatusType.value = 'warning'
          } else if (res.status === 'expired' || res.status === 'refused') {
            stopQRPoll()
            qrStatusText.value =
              res.status === 'expired' ? '二维码已过期，请重新生成' : '已取消登录'
            qrStatusType.value = 'warning'
          } else if (res.status === 'error') {
            stopQRPoll()
            qrStatusText.value = res.msg || '查询扫码状态失败，请刷新二维码重试'
            qrStatusType.value = 'error'
          } else if (res.status === 'waiting') {
            qrStatusText.value = '请使用手机扫码登录'
            qrStatusType.value = 'info'
          }
          if (++ticks > 180) {
            stopQRPoll()
            qrStatusText.value = '扫码超时，请重新生成二维码'
            qrStatusType.value = 'warning'
          }
        } catch (err: any) {
          qrStatusText.value = err?.message || '查询扫码状态失败，请刷新二维码重试'
          qrStatusType.value = 'error'
        } finally {
          qrPolling = false
        }
      }, 2000)
    } catch {
      qrStatusText.value = '二维码生成失败，请稍后重试'
      qrStatusType.value = 'error'
    } finally {
      qrLoading.value = false
    }
  }
</script>
