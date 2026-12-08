<template>
  <el-card>
    <template #header>
      <div class="card-header">
        <span>全局 Embedding 提供商（知识库 / RAG 向量化）</span>
        <div>
          <el-button :loading="saving" type="primary" @click="save">保存配置</el-button>
          <el-button :loading="loading" @click="load">刷新</el-button>
        </div>
      </div>
    </template>

    <el-alert type="info" :closable="false" show-icon style="margin-bottom: 16px">
      <template #title>
        Embedding 与 LLM 是两条独立链路，需单独配置（不会跟随「模型列表」里的模型）。
      </template>
      <div>
        向量表维度固定 <b>1024</b>（pgvector 兼容），请选用输出 1024 维的模型：
        bge-m3 / Qwen text-embedding-v3（需显式 dimension=1024）/ OpenAI text-embedding-3-large（需显式 dimensions=1024）。
        非 1024 维会在调用侧强制回落并告警。
      </div>
    </el-alert>

    <el-form :model="form" label-width="130px" style="max-width: 720px">
      <el-form-item label="启用">
        <el-switch v-model="form.enabled" />
        <span class="hint">关闭后回落到 config.yaml / 环境变量 / 内置默认（127.0.0.1:8208）</span>
      </el-form-item>

      <el-form-item label="接入地址 base_url" required>
        <el-input v-model="form.base_url" placeholder="如 https://api.siliconflow.cn/v1 或 http://内网网关:端口/v1" />
      </el-form-item>

      <el-form-item label="模型 model" required>
        <el-input v-model="form.model" placeholder="如 bge-m3 / text-embedding-v3" />
      </el-form-item>

      <el-form-item label="API Key">
        <el-input
          v-model="form.api_key"
          type="password"
          show-password
          :placeholder="form.api_key_set ? '已保存密钥；留空表示沿用现有密钥，输入则覆盖' : '输入 API Key'"
        />
      </el-form-item>

      <el-form-item label="协议 protocol">
        <el-radio-group v-model="form.protocol">
          <el-radio value="openai">OpenAI 兼容（{base}/v1/embeddings）</el-radio>
          <el-radio value="tei">TEI 原生（{base}/embed）</el-radio>
        </el-radio-group>
      </el-form-item>

      <el-form-item label="维度 dimensions">
        <el-radio-group v-model="form.dimensions">
          <el-radio :value="0">不发送（原生 1024 维模型）</el-radio>
          <el-radio :value="1024">1024（需显式指定维度的模型）</el-radio>
        </el-radio-group>
        <div class="hint-block">
          NVIDIA nemotron-* 等模型默认输出 4096 维，<b>必须选 1024</b> 才能落入 pgvector。
        </div>
      </el-form-item>

      <el-form-item label="input_type">
        <el-radio-group v-model="form.input_type">
          <el-radio value="">不发送（对称模型，如 bge-m3）</el-radio>
          <el-radio value="passage">passage（非对称模型，如 NVIDIA nemotron-*）</el-radio>
        </el-radio-group>
        <div class="hint-block">
          非对称模型的 <code>input_type</code> 是<b>必填</b>，不传会 400。
          选 <code>passage</code> 时：建库（批量）发 passage，检索自动改发 query——无需手动切换。
        </div>
      </el-form-item>
    </el-form>

    <el-descriptions v-if="loaded" :column="2" border size="small" style="margin-top: 12px; max-width: 720px">
      <el-descriptions-item label="当前生效状态">
        <el-tag :type="form.enabled ? 'success' : 'info'">{{ form.enabled ? '已启用' : '未启用' }}</el-tag>
      </el-descriptions-item>
      <el-descriptions-item label="密钥">
        <el-tag :type="form.api_key_set ? 'success' : 'warning'">{{ form.api_key_set ? '已配置' : '未配置' }}</el-tag>
      </el-descriptions-item>
      <el-descriptions-item label="多账号池">
        {{ accounts.length }} 个（高级用法，接口 accounts 字段）
      </el-descriptions-item>
      <el-descriptions-item label="说明">
        保存后本进程立即生效，其余实例最多等一个缓存周期
      </el-descriptions-item>
    </el-descriptions>
  </el-card>
</template>

<script setup>
import { ref, reactive, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import http from '@/utils/request'

// GET/PUT /api/llm/embedding-config
// 出入参（后端 controller/embedding_config.go）：
//   GET  → { enabled, base_url, model, protocol, dimensions, api_key_set, accounts[] }（api_key 脱敏）
//   PUT  → { enabled, base_url, api_key, model, protocol, dimensions, accounts }
//          api_key 留空 = 沿用已存密钥；dimensions 仅 0 或 1024；启用时 base_url+model 必填
const form = reactive({
  enabled: false,
  base_url: '',
  model: '',
  api_key: '',
  api_key_set: false,
  protocol: 'openai',
  dimensions: 0,
  input_type: ''
})
const accounts = ref([])
const loading = ref(false)
const saving = ref(false)
const loaded = ref(false)

async function load () {
  loading.value = true
  try {
    const res = await http.get('/api/llm/embedding-config')
    const d = res?.data ?? res ?? {}
    form.enabled = !!d.enabled
    form.base_url = d.base_url || ''
    form.model = d.model || ''
    form.protocol = d.protocol || 'openai'
    form.dimensions = d.dimensions === 1024 ? 1024 : 0
    form.input_type = d.input_type || ''
    form.api_key_set = !!d.api_key_set
    form.api_key = '' // 永不回显明文
    accounts.value = Array.isArray(d.accounts) ? d.accounts : []
    loaded.value = true
  } catch (e) {
    ElMessage.error(e?.message || '读取 Embedding 配置失败')
  } finally {
    loading.value = false
  }
}

async function save () {
  if (form.enabled && (!form.base_url.trim() || !form.model.trim())) {
    ElMessage.error('启用时 base_url 与 model 必填')
    return
  }
  saving.value = true
  try {
    const payload = {
      enabled: form.enabled,
      base_url: form.base_url.trim(),
      model: form.model.trim(),
      protocol: form.protocol,
      dimensions: form.dimensions,
      input_type: form.input_type,
      // 留空 → 后端沿用已存 key；accounts 不传 → 后端沿用现有账号池
      ...(form.api_key ? { api_key: form.api_key } : {})
    }
    await http.put('/api/llm/embedding-config', payload)
    ElMessage.success('已保存')
    form.api_key = ''
    await load()
  } catch (e) {
    ElMessage.error(e?.message || '保存 Embedding 配置失败')
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.card-header { display: flex; justify-content: space-between; align-items: center; }
.hint { margin-left: 12px; color: #909399; font-size: 12px; }
.hint-block { margin-top: 4px; color: #909399; font-size: 12px; line-height: 1.6; }
</style>
