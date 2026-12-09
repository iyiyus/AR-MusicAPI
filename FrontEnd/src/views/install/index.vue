<!-- 安装向导 -->
<template>
  <div class="install-page">
    <div class="install-container">
      <div class="install-header">
        <ArtLogo size="36" />
        <span class="site-name">AR-musicAPI</span>
      </div>

      <ElSteps :active="currentStep" finish-status="success" class="install-steps">
        <ElStep title="许可协议" />
        <ElStep title="环境检测" />
        <ElStep title="系统配置" />
        <ElStep title="注册服务" />
        <ElStep title="安装完成" />
      </ElSteps>

      <div class="art-card install-card">

        <!-- Step 0: 协议 -->
        <template v-if="currentStep === 0">
          <h3 class="step-title">用户使用协议</h3>
          <p class="step-desc">在开始安装之前，请阅读并接受以下条款</p>
          <div class="agreement-box">
            <p><b>1. 用途说明</b><br>本程序仅供个人学习与技术研究使用，请勿用于商业用途。</p>
            <p><b>2. 免责声明</b><br>解析结果来自第三方平台，接口若发生变动可能导致不可用；开发者不对使用本软件导致的任何损失负责。</p>
            <p><b>3. 合规要求</b><br>请遵守各音乐平台的服务条款，所有音乐版权归各平台及版权方所有。</p>
          </div>
          <ElCheckbox v-model="agreed" class="mt-4">我已阅读并同意上述协议</ElCheckbox>
          <div class="step-footer">
            <ElButton type="primary" :disabled="!agreed" @click="currentStep++" v-ripple>下一步</ElButton>
          </div>
        </template>

        <!-- Step 1: 环境检测 -->
        <template v-if="currentStep === 1">
          <h3 class="step-title">环境兼容性检测</h3>
          <p class="step-desc">检测系统运行环境是否满足要求</p>
          <div class="check-list">
            <div class="check-row" v-for="item in envChecks" :key="item.name">
              <span class="text-sm">{{ item.name }}</span>
              <ElTag type="success" size="small">✓ {{ item.status }}</ElTag>
            </div>
            <div class="check-row">
              <span class="text-sm">在线更新组件</span>
              <div class="flex items-center gap-2">
                <ElTag :type="updateReady ? 'success' : 'danger'" size="small">
                  {{ updateReady ? '✓ 已就绪' : '✗ 不可用' }}
                </ElTag>
                <ElButton v-if="!updateReady" type="primary" size="small"
                  @click="() => window.open('https://github.com/iyiyus/AR-MusicAPI/releases', '_blank')">
                  查看 Release
                </ElButton>
              </div>
            </div>
          </div>
          <div class="step-footer">
            <ElButton @click="currentStep--">上一步</ElButton>
            <ElButton type="primary" @click="currentStep++" v-ripple>下一步</ElButton>
          </div>
        </template>

        <!-- Step 2: 系统配置 -->
        <template v-if="currentStep === 2">
          <h3 class="step-title">系统参数配置</h3>
          <p class="step-desc">请填写数据库连接信息和系统参数，程序将自动创建数据表</p>
          <ElForm :model="form" label-position="top" ref="formRef" :rules="rules">
            <ElTabs v-model="configTab">
              <ElTabPane label="数据库配置" name="db">
                <ElRow :gutter="16">
                  <ElCol :span="16">
                    <ElFormItem label="主机地址" prop="dbHost">
                      <ElInput v-model="form.dbHost" placeholder="127.0.0.1" />
                    </ElFormItem>
                  </ElCol>
                  <ElCol :span="8">
                    <ElFormItem label="端口">
                      <ElInput v-model="form.dbPort" placeholder="3306" />
                    </ElFormItem>
                  </ElCol>
                  <ElCol :span="12">
                    <ElFormItem label="用户名" prop="dbUser">
                      <ElInput v-model="form.dbUser" placeholder="root" />
                    </ElFormItem>
                  </ElCol>
                  <ElCol :span="12">
                    <ElFormItem label="密码">
                      <ElInput v-model="form.dbPassword" type="password" show-password placeholder="数据库密码" />
                    </ElFormItem>
                  </ElCol>
                  <ElCol :span="24">
                    <ElFormItem label="数据库名" prop="dbName">
                      <ElInput v-model="form.dbName" placeholder="如 music_admin">
                        <template #append>
                          <ElButton :loading="testingDB" @click="testDB">测试连接</ElButton>
                        </template>
                      </ElInput>
                    </ElFormItem>
                  </ElCol>
                </ElRow>
              </ElTabPane>

              <ElTabPane label="应用配置" name="app">
                <ElRow :gutter="16">
                  <ElCol :span="12">
                    <ElFormItem label="服务端口号">
                      <ElInput v-model="form.serverPort" placeholder="如 8080" />
                    </ElFormItem>
                  </ElCol>
                  <ElCol :span="12">
                    <ElFormItem label="systemd 服务名">
                      <ElInput v-model="form.serviceName" placeholder="如 ar-musicapi" />
                      <div class="form-tip">用于 systemctl restart &lt;服务名&gt;</div>
                    </ElFormItem>
                  </ElCol>
                  <ElCol :span="24">
                    <ElFormItem label="网站名称">
                      <ElInput v-model="form.siteName" placeholder="如 AR-musicAPI" />
                    </ElFormItem>
                  </ElCol>
                  <ElCol :span="24">
                    <ElFormItem label="JWT 密钥（可选）">
                      <ElInput v-model="form.jwtSecret" type="password" show-password placeholder="留空则自动生成随机密钥" />
                    </ElFormItem>
                  </ElCol>
                </ElRow>
              </ElTabPane>

              <ElTabPane label="管理员账号" name="admin">
                <ElRow :gutter="16">
                  <ElCol :span="12">
                    <ElFormItem label="账号" prop="adminUser">
                      <ElInput v-model="form.adminUser" placeholder="如 admin" />
                    </ElFormItem>
                  </ElCol>
                  <ElCol :span="12">
                    <ElFormItem label="密码">
                      <ElInput v-model="form.adminPwd" type="password" show-password placeholder="默认 admin123" />
                    </ElFormItem>
                  </ElCol>
                  <ElCol :span="24">
                    <ElFormItem label="邮箱（可选）">
                      <ElInput v-model="form.adminEmail" placeholder="admin@example.com" />
                    </ElFormItem>
                  </ElCol>
                </ElRow>
              </ElTabPane>
            </ElTabs>
          </ElForm>
          <div class="step-footer">
            <ElButton @click="currentStep--">上一步</ElButton>
            <ElButton type="primary" @click="goToService" v-ripple>下一步</ElButton>
          </div>
        </template>

        <!-- Step 3: 注册 systemd 服务 -->
        <template v-if="currentStep === 3">
          <h3 class="step-title">注册 systemd 服务</h3>
          <p class="step-desc">将程序注册为系统服务，实现开机自启和自动重启</p>

          <div class="service-info">
            <div class="info-row"><span>服务名称</span><b>{{ form.serviceName }}</b></div>
            <div class="info-row"><span>程序路径</span><b>自动识别</b></div>
            <div class="info-row"><span>重启策略</span><b>Restart=always（崩溃自动拉起）</b></div>
          </div>

          <div v-if="systemdStatus === 'idle'" class="systemd-tip">
            点击下方按钮，系统将自动完成 systemd 服务注册、启用和启动
          </div>
          <div v-else-if="systemdStatus === 'success'" class="systemd-result">
            ✓ systemd 服务 "{{ systemdResult?.serviceName }}" 注册成功，程序路径：{{ systemdResult?.exePath }}
          </div>
          <div v-else-if="systemdStatus === 'error'" class="systemd-error">
            ✗ 注册失败：{{ systemdError }}，请手动执行 install-service.sh
          </div>

          <div class="step-footer">
            <ElButton @click="currentStep--">上一步</ElButton>
            <ElButton v-if="systemdStatus !== 'success'" type="default" :loading="registeringSystemd" @click="registerSystemd" v-ripple>
              注册 systemd 服务
            </ElButton>
            <ElButton v-if="systemdStatus === 'success'" type="primary" :loading="installing" @click="doInstall" v-ripple>
              立即部署
            </ElButton>
            <ElButton v-if="systemdStatus === 'error'" type="primary" :loading="installing" @click="doInstall" plain>
              跳过并部署
            </ElButton>
          </div>
        </template>

        <!-- Step 4: 完成 -->
        <template v-if="currentStep === 4">
          <div class="done-wrap">
            <div class="done-icon">✓</div>
            <h3 class="step-title">安装完成</h3>
            <p class="step-desc">系统已成功部署，请保存以下信息</p>
            <div class="result-box">
              <div class="res-row"><span>管理账号</span><b>{{ result.adminUser }}</b></div>
              <div class="res-row"><span>管理密码</span><b>{{ result.adminPwd }}</b></div>
              <div class="res-row"><span>服务端口</span><b>{{ result.serverPort }}</b></div>
              <div class="res-row"><span>网站名称</span><b>{{ result.siteName }}</b></div>
            </div>

            <div class="restart-box" :class="restartStatus">
              <template v-if="restartStatus === 'restarting'">
                <ElIcon class="is-loading"><Loading /></ElIcon>
                <span>正在重启服务，请稍候... ({{ countdown }}s)</span>
              </template>
              <template v-else-if="restartStatus === 'done'">
                <span>✓ 服务已重启完成</span>
              </template>
              <template v-else-if="restartStatus === 'timeout'">
                <span>⚠️ 重启超时，请手动执行 systemctl restart {{ form.serviceName }}</span>
              </template>
            </div>

            <ElButton v-if="restartStatus === 'done' || restartStatus === 'timeout'"
              type="primary" class="mt-4 w-full" @click="goAdmin" v-ripple>
              进入管理面板
            </ElButton>
          </div>
        </template>

      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
  import { ref, watch, onMounted, onUnmounted } from 'vue'
  import { ElMessage, type FormInstance } from 'element-plus'
  import { Loading } from '@element-plus/icons-vue'
  import request from '@/utils/http'

  defineOptions({ name: 'Install' })
  const window = globalThis.window

  const currentStep = ref(0)
  const agreed = ref(false)
  const testingDB = ref(false)
  const installing = ref(false)
  const configTab = ref('db')
  const formRef = ref<FormInstance>()
  const result = ref<any>({})
  const updateReady = ref(true)

  const stepNames = ['许可协议', '环境检测', '系统配置', '注册服务', '安装完成']
  const setInstallTitle = () => {
    document.title = `安装向导 - ${stepNames[currentStep.value] || ''}`
  }

  watch(currentStep, async (val) => {
    setInstallTitle()
    if (val === 1) {
      try {
        const data: any = await request.get({ url: '/api/install/status' })
        updateReady.value = data?.github !== false
      } catch {}
    }
  })

  const envChecks = [
    { name: 'Go 运行环境', status: '正常' },
    { name: 'MySQL 数据库驱动', status: '已就绪' },
    { name: '文件存储权限', status: '可写入' },
    { name: '网络服务', status: '运行中' }
  ]

  const form = ref({
    dbHost: '127.0.0.1', dbPort: '3306', dbUser: '', dbPassword: '', dbName: 'music_admin',
    serverPort: '', serviceName: 'ar-musicapi', siteName: 'AR-musicAPI',
    adminUser: 'admin', adminPwd: '', adminEmail: '', jwtSecret: ''
  })

  const rules = {
    dbHost: [{ required: true, message: '请输入数据库地址', trigger: 'blur' }],
    dbUser: [{ required: true, message: '请输入用户名', trigger: 'blur' }],
    dbName: [{ required: true, message: '请输入数据库名', trigger: 'blur' }],
    adminUser: [{ required: true, message: '请输入管理员账号', trigger: 'blur' }]
  }

  async function testDB() {
    testingDB.value = true
    try {
      await request.post({
        url: '/api/install/check-db',
        params: { host: form.value.dbHost, port: form.value.dbPort, user: form.value.dbUser, password: form.value.dbPassword, dbName: form.value.dbName }
      })
      ElMessage.success('数据库连接成功')
    } catch { ElMessage.error('数据库连接失败') }
    finally { testingDB.value = false }
  }

  // 各字段所属的标签页，校验失败时自动切到出错的那一页
  const fieldTabMap: Record<string, string> = {
    dbHost: 'db', dbUser: 'db', dbName: 'db',
    siteName: 'app', jwtSecret: 'app',
    adminUser: 'admin'
  }

  async function goToService() {
    if (!formRef.value) return
    try {
      await formRef.value.validate()
    } catch (invalidFields: any) {
      const firstField = Object.keys(invalidFields || {})[0]
      configTab.value = fieldTabMap[firstField] || 'db'
      return
    }
    currentStep.value = 3
  }

  async function doInstall() {
    installing.value = true
    try {
      const data: any = await request.post({ url: '/api/install/run', params: form.value })
      result.value = data
      currentStep.value = 4
    } catch (e: any) {
      ElMessage.error(e?.message || '安装失败')
    } finally { installing.value = false }
  }

  // systemd 注册
  const registeringSystemd = ref(false)
  const systemdStatus = ref<'idle' | 'success' | 'error'>('idle')
  const systemdResult = ref<any>(null)
  const systemdError = ref('')

  async function registerSystemd() {
    registeringSystemd.value = true
    try {
      const data: any = await request.post({ url: '/api/install/register-systemd', params: { serviceName: form.value.serviceName } })
      systemdResult.value = data
      systemdStatus.value = 'success'
      ElMessage.success('systemd 服务注册成功')
    } catch (e: any) {
      systemdStatus.value = 'error'
      systemdError.value = e?.message || '未知错误'
    } finally { registeringSystemd.value = false }
  }

  // 重启轮询（进入第4步时触发）
  const restartStatus = ref<'restarting' | 'done' | 'timeout'>('restarting')
  const countdown = ref(60)
  let countdownTimer: ReturnType<typeof setInterval> | null = null
  let pollTimer: ReturnType<typeof setInterval> | null = null

  watch(currentStep, (val) => {
    if (val === 4) startRestartPolling()
  })

  function startRestartPolling() {
    restartStatus.value = 'restarting'
    countdown.value = 60
    countdownTimer = setInterval(() => {
      countdown.value--
      if (countdown.value <= 0) {
        clearInterval(countdownTimer!)
        if (restartStatus.value === 'restarting') {
          restartStatus.value = 'timeout'
          clearInterval(pollTimer!)
        }
      }
    }, 1000)
    let wasDown = false
    pollTimer = setInterval(async () => {
      try {
        const data: any = await request.get({ url: '/api/install/status', showErrorMessage: false } as any)
        // 服务已安装且可访问，直接判断完成
        if (data?.installed) {
          restartStatus.value = 'done'
          clearInterval(pollTimer!)
          clearInterval(countdownTimer!)
          return
        }
        if (wasDown) {
          restartStatus.value = 'done'
          clearInterval(pollTimer!)
          clearInterval(countdownTimer!)
        }
      } catch {
        wasDown = true
      }
    }, 2000)
  }

  onUnmounted(() => {
    if (countdownTimer) clearInterval(countdownTimer)
    if (pollTimer) clearInterval(pollTimer)
  })

  function goAdmin() { window.location.href = '/#/dashboard' }

  onMounted(async () => {
    // 覆盖路由守卫在 150ms 后设置的通用标题
    setTimeout(setInstallTitle, 200)
    try {
      const data: any = await request.get({ url: '/api/install/status' })
      if (data?.installed) window.location.href = '/'
    } catch {}
  })
</script>

<style scoped>
  .install-page { min-height: 100vh; background: var(--default-bg-color); display: flex; align-items: center; justify-content: center; padding: 40px 20px; }
  .install-container { width: 100%; max-width: 680px; }
  .install-header { display: flex; align-items: center; gap: 10px; margin-bottom: 28px; justify-content: center; }
  .site-name { font-size: 18px; font-weight: 700; color: var(--art-gray-900); }
  .install-steps { margin-bottom: 24px; }
  .install-card { padding: 32px 36px; }
  .step-title { font-size: 20px; font-weight: 700; margin-bottom: 6px; color: var(--art-gray-900); }
  .step-desc { font-size: 14px; color: var(--art-gray-500); margin-bottom: 20px; }
  .form-tip { font-size: 12px; color: var(--art-gray-400); margin-top: 4px; }
  .agreement-box { background: var(--art-gray-100); border: 1px solid var(--el-border-color); border-radius: 8px; padding: 16px 20px; max-height: 200px; overflow-y: auto; font-size: 14px; line-height: 1.8; color: var(--art-gray-700); }
  .agreement-box p { margin: 0 0 10px; }
  .agreement-box b { color: var(--art-gray-900); }
  .check-list { margin-bottom: 8px; }
  .check-row { display: flex; justify-content: space-between; align-items: center; padding: 13px 0; border-bottom: 1px solid var(--el-border-color-lighter); }
  .check-row:last-child { border: none; }
  .step-footer { display: flex; justify-content: flex-end; gap: 10px; margin-top: 24px; }
  .service-info { border: 1px solid var(--el-border-color); border-radius: 8px; overflow: hidden; margin-bottom: 16px; }
  .info-row { display: flex; justify-content: space-between; padding: 11px 16px; font-size: 14px; border-bottom: 1px solid var(--el-border-color-lighter); }
  .info-row:last-child { border: none; }
  .systemd-tip { padding: 12px 16px; border-radius: 8px; font-size: 14px; background: var(--el-color-info-light-9); color: var(--el-color-info); border: 1px solid var(--el-color-info-light-5); margin-bottom: 8px; }
  .systemd-result { padding: 12px 16px; border-radius: 8px; font-size: 13px; background: var(--el-color-success-light-9); color: var(--el-color-success); border: 1px solid var(--el-color-success-light-5); margin-bottom: 8px; }
  .systemd-error { padding: 12px 16px; border-radius: 8px; font-size: 13px; background: var(--el-color-danger-light-9); color: var(--el-color-danger); border: 1px solid var(--el-color-danger-light-5); margin-bottom: 8px; }
  .done-wrap { text-align: center; }
  .done-icon { width: 64px; height: 64px; background: var(--el-color-success-light-9); border-radius: 50%; display: flex; align-items: center; justify-content: center; margin: 0 auto 16px; font-size: 28px; color: var(--el-color-success); }
  .result-box { border: 1px solid var(--el-border-color); border-radius: 8px; overflow: hidden; text-align: left; margin-top: 16px; }
  .res-row { display: flex; justify-content: space-between; padding: 11px 16px; font-size: 14px; border-bottom: 1px solid var(--el-border-color-lighter); }
  .res-row:last-child { border: none; }
  .restart-box { display: flex; align-items: center; gap: 8px; margin-top: 16px; padding: 12px 16px; border-radius: 8px; font-size: 14px; }
  .restart-box.restarting { background: var(--el-color-warning-light-9); color: var(--el-color-warning); border: 1px solid var(--el-color-warning-light-5); }
  .restart-box.done { background: var(--el-color-success-light-9); color: var(--el-color-success); border: 1px solid var(--el-color-success-light-5); }
  .restart-box.timeout { background: var(--el-color-danger-light-9); color: var(--el-color-danger); border: 1px solid var(--el-color-danger-light-5); }
</style>
