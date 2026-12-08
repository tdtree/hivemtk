<template>
  <el-card>
    <template #header>
      <div class="card-header">
        <span>全局 Rerank 提供商（知识库重排）</span>
        <div>
          <el-button :loading="saving" type="primary" @click="save">保存配置</el-button>
          <el-button :loading="loading" @click="load">刷新</el-button>
        </div>
      </div>
    </template>

    <el-alert type="info" :closable="false" show-icon style="margin-bottom: 16px">
      <template #title>
        Rerank 与 LLM、Embedding 是三条独立链路，需单独配置。
      </template>
      <div>
        重排用于在向量检索后对候选文档二次排序。留空则回落到 config.yaml 的
        <code>inference.rerank</code>（默认 <code>127.0.0.1:8209</code> 本地栈）。
      </div>
    </el-alert>

    <el-form :model="form" label-width="130px" style="max-width: 760px">
      <el-form-item label="启用">
        <el-switch v-model="form.enabled" />
      </el-form-item>

      <el-form-item label="接入地址 base_url" required>
        <el-input v-model="form.base_url" placeholder="如 https://ai.api.nvidia.com 或完整 invoke_url" />
        <div class="hint-block">
          NVIDIA 协议可填裸域名，也可直接粘贴官方 invoke_url（含 <code>/reranking</code>），两种都能识别。
        </div>
      </el-form-item>

      <el-form-item label="模型 model" required>
        <el-input v-model="form.model" placeholder="如 nvidia/nemotron-3.5-rerank-8b" />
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
        <el-select v-model="form.protocol" style="width: 100%">
          <el-option value="" label="自动推断（按 base_url 域名）" />
          <el-option value="openai" label="OpenAI 兼容：{base}/v1/rerank（{model,query,documents}）" />
          <el-option value="tei" label="TEI 原生：{base}/rerank（{query,texts}）" />
          <el-option value="dashscope" label="DashScope 原生：text-rerank 端点" />
          <el-option value="nvidia" label="NVIDIA NIM：{base}/v1/retrieval/nvidia/{model}/reranking" />
        </el-select>
        <div class="hint-block">
          NVIDIA 的请求体是 <code>query.text</code> + <code>passages[].text</code>，与 OpenAI 兼容格式不同，必须选 <code>nvidia</code>。
          其返回的是 logit（可为负），系统会自动 sigmoid 归一到 0~1 后再套阈值。
        </div>
      </el-form-item>
    </el-form>

    <el-descriptions v-if="loaded" :column="2" border size="small" style="margin-top: 12px; max-width: 760px">
      <el-descriptions-item label="当前生效状态">
        <el-tag :type="form.enabled ? 'success' : 'info'">{{ form.enabled ? '已启用' : '未启用（回落 config.yaml）' }}</el-tag>
      </el-descriptions-item>
      <el-descriptions-item label="密钥">
        <el-tag :type="form.api_key_set ? 'success' : 'warning'">{{ form.api_key_set ? '已配置' : '未配置' }}</el-tag>
      </el-descriptions-item>
      <el-descriptions-item label="多账号池">
        {{ accounts.length }} 个（高级用法，接口 accounts 字段）
      </el-descriptions-item>
      <el-descriptions-item label="说明">
        保存后本进程立即生效；每知识库可再单独覆盖（优先级更高）
      </el-descriptions-item>
    </el-descriptions>
  </el-card>
</template>

<script setup>
import { ref, reactive, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import http from '@/utils/request'

// GET/PUT /api/llm/rerank-config
//   GET → { enabled, base_url, model, protocol, api_key_set, accounts[] }
//   PUT → { enabled, base_url, api_key, model, protocol, accounts }
//   api_key 留空 = 沿用已存密钥；启用时 base_url + model 必填
const form = reactive({
  enabled: false,
  base_url: '',
  model: '',
  api_key: '',
  api_key_set: false,
  protocol: ''
})
const accounts = ref([])
const loading = ref(false)
const saving = ref(false)
const loaded = ref(false)

async function load () {
  loading.value = true
  try {
    const res = await http.get('/api/llm/rerank-config')
    const d = res?.data ?? res ?? {}
    form.enabled = !!d.enabled
    form.base_url = d.base_url || ''
    form.model = d.model || ''
    form.protocol = d.protocol || ''
    form.api_key_set = !!d.api_key_set
    form.api_key = ''
    accounts.value = Array.isArray(d.accounts) ? d.accounts : []
    loaded.value = true
  } catch (e) {
    ElMessage.error(e?.message || '读取 Rerank 配置失败')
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
      ...(form.api_key ? { api_key: form.api_key } : {})
    }
    await http.put('/api/llm/rerank-config', payload)
    ElMessage.success('已保存')
    form.api_key = ''
    await load()
  } catch (e) {
    ElMessage.error(e?.message || '保存 Rerank 配置失败')
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.card-header { display: flex; justify-content: space-between; align-items: center; }
.hint-block { margin-top: 4px; color: #909399; font-size: 12px; line-height: 1.6; }
</style>
