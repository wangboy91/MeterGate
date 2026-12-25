<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElAlert, ElButton, ElDatePicker, ElInput, ElOption, ElSelect, ElTable, ElTableColumn } from 'element-plus'

type Row = Record<string, any>
const props = defineProps<{
  appId: string
  app: Row
  platform: boolean
  api: (path: string) => Promise<Row[]>
  refresh: number
  initialKey: string
  initialMember: string
}>()
defineEmits<{ request: [id: string] }>()
const dimensions: Record<string,string> = {
  member:'会员 ID', model:'实际模型', feature:'功能', request:'请求号',
  modality:'模型类型', alias:'模型别名', key:'API Key', session:'会话摘要'
}
const modalities: Record<string,string> = {
  chat:'文本', image:'图片', video:'视频', speech:'语音合成', transcriptions:'语音转写'
}
const by = ref('member')
const member = ref('')
const query = ref('')
const feature = ref('')
const model = ref('')
const period = ref('month')
const dates = ref<string[] | null>(null)
const rows = ref<Row[]>([])
const total = ref<Row>({})
const error = ref('')
const loading = ref(false)
const page = ref(0)
const count = (n: number) => (n || 0).toLocaleString('zh-CN')
const money = (n: number) => '$' + ((n || 0) / 1e6).toFixed(6)
const hasFilter = computed(() => member.value || query.value || feature.value || model.value)
const moneyFields: Record<string,string> = {
  cost:'已知成本', confirmed_cost:'已核实', estimated_cost:'未核实估算',
  reserved:'未知部分预留', savings:'缓存净节省估算'
}
const metrics: Record<string,string> = {
  requests:'请求数', attempts:'尝试数', input:'输入 Token', output:'输出 Token',
  cached:'其中缓存读取', written:'其中缓存写入', images:'图片（张）', video_seconds:'视频（秒）',
  speech_characters:'合成（字符）', audio_seconds:'转写（秒）', unknown:'用量未知次数',
  failed_requests:'失败或取消请求', failures:'HTTP 错误次数', running:'执行中', review:'待核对请求', pinned:'会话复用'
}
const view = ref('summary')
const views = computed(() => [
  ['summary','汇总'], ['text','文本与缓存'], ['media','多媒体'],
  ...(props.platform ? [['costs','成本明细']] : []), ['status','执行情况']
])
const fields = computed<Record<string,string>>(() => {
  const groups: Record<string,string[]> = {
    summary:['requests','attempts','input','output', ...(props.platform ? ['cost','unknown_cost'] : ['unknown'])],
    text:['input','output','cached','written','pinned', ...(props.platform ? ['savings'] : [])],
    media:['images','video_seconds','speech_characters','audio_seconds','unknown'],
    costs:['cost','confirmed_cost','estimated_cost','reserved','unknown_cost'],
    status:['requests','attempts','failures','failed_requests','running','review']
  }
  const labels:Record<string,string> = {...metrics,...moneyFields,unknown_cost:'成本未知'}
  return Object.fromEntries(groups[view.value].map(k=>[k,labels[k]]))
})
function metricValue(row:Row,key:string) {
  if(key==='cost' && row.unknown_cost===row.attempts) return '待核对'
  if(key==='unknown_cost') return row[key] ? count(row[key])+' 次' : '—'
  return key in moneyFields ? money(row[key]) : count(row[key])
}
function label(id:string) {
  if (by.value === 'key') return props.app.Keys?.[id]?.Name || id
  if (by.value === 'feature') return props.app.Features?.[id]?.Name || id
  if (by.value === 'modality') return modalities[id] || id
  return id || '未指定'
}

// Ignore outdated responses when a filter changes during a slow query.
let generation = 0
async function load(next = 0) {
  const current = ++generation
  page.value = next
  rows.value = []
  total.value = {}
  error.value = ''
  loading.value = false
  if (!props.appId || (period.value === 'custom' && dates.value?.length !== 2)) return
  loading.value = true
  const params = new URLSearchParams({
    member:member.value.trim(), feature:feature.value, model:model.value,
    q:query.value.trim(), period:period.value
  })
  if (period.value === 'custom' && dates.value) {
    params.set('from',dates.value[0])
    params.set('to',dates.value[1])
  }
  const url = '/apps/'+encodeURIComponent(props.appId)+'/records/usage?'+params
  try {
    const [summary,items] = await Promise.all([
      props.api(url+'&by=total'), props.api(url+'&by='+by.value+'&offset='+next*100)
    ])
    if (current !== generation) return
    total.value = summary[0] || {}
    rows.value = items
  } catch (e) {
    if (current === generation) error.value = e instanceof Error ? e.message : '用量查询失败'
  } finally {
    if (current === generation) loading.value = false
  }
}
function reset() {
  member.value = query.value = feature.value = model.value = ''
  by.value = 'member'
  void load()
}
function drill(field:string, id:string, dimension:string) {
  if (field === 'member') member.value = id
  if (field === 'model') model.value = id
  if (field === 'feature') feature.value = id
  by.value = dimension
  void load()
}
watch(() => [props.initialKey, props.initialMember], () => {
  member.value = props.initialMember
  query.value = props.initialKey
  model.value = feature.value = ''
  by.value = member.value ? 'model' : query.value ? 'key' : 'member'
}, {immediate:true})
watch(() => props.refresh, () => load(), {immediate:true})
</script>

<template>
  <div class="report">
    <div class="controls">
      <ElSelect v-model="period" aria-label="统计周期" @change="load()">
        <ElOption label="今日 UTC" value="day"/><ElOption label="本月 UTC" value="month"/>
        <ElOption label="全部时间" value="all"/><ElOption label="自定义日期" value="custom"/>
      </ElSelect>
      <ElDatePicker v-if="period==='custom'" v-model="dates" type="daterange" value-format="YYYY-MM-DD"
        start-placeholder="开始日期 UTC" end-placeholder="结束日期 UTC" @change="load()"/>
      <ElInput v-model="member" clearable placeholder="精确查询会员 ID" @keyup.enter="load()" @clear="load()"/>
      <ElSelect v-model="feature" clearable filterable placeholder="全部功能" @change="load()">
        <ElOption v-for="(f,id) in app.Features" :key="id" :value="id" :label="f.Name+' · '+id"/>
      </ElSelect>
      <ElInput v-model="query" clearable placeholder="Key、会话、别名或请求号" @keyup.enter="load()" @clear="load()"/>
      <ElButton type="primary" :loading="loading" @click="load()">查询</ElButton>
      <ElButton v-if="hasFilter" @click="reset">清除筛选</ElButton>
    </div>
    <ElAlert v-if="error" type="error" :title="error" :closable="false"/>
    <ElAlert v-else-if="period==='custom'&&!dates?.length" title="请选择起止日期，按 UTC 自然日统计" type="info" :closable="false"/>
    <template v-else>
      <div class="summary">
        <div><span>请求数</span><strong>{{count(total.requests)}}</strong><small>{{count(total.attempts)}} 次上游尝试</small></div>
        <div><span>文本 Token</span><strong>{{count(total.input+total.output)}}</strong><small>输入 {{count(total.input)}} · 输出 {{count(total.output)}}</small></div>
        <div><span>图片与视频</span><strong>{{count(total.images)}} 张 · {{count(total.video_seconds)}} 秒</strong>
          <small>合成 {{count(total.speech_characters)}} 字符 · 转写 {{count(total.audio_seconds)}} 秒</small></div>
        <div v-if="platform"><span>已知成本（美元）</span><strong>{{money(total.cost)}}</strong>
          <small>已核实 {{money(total.confirmed_cost)}}<br/>未核实估算 {{money(total.estimated_cost)}}</small></div>
        <div v-if="platform"><span>成本未知</span><strong>{{count(total.unknown_cost)}} 次</strong>
          <small>另预留 {{money(total.reserved)}}</small></div>
        <div v-else><span>用量未知</span><strong>{{count(total.unknown)}} 次</strong><small>待核对请求 {{count(total.review)}}</small></div>
      </div>
      <section class="panel">
        <div class="controls">
          <ElSelect v-model="by" aria-label="用量分组" @change="load()">
            <ElOption v-for="(name,id) in dimensions" :key="id" :label="'按'+name" :value="id"/>
          </ElSelect>
          <span v-if="member">会员 {{member}}</span>
          <ElButton v-if="model" text @click="model='';by='model';load()">{{model}} ×</ElButton>
          <div class="views">
            <button v-for="[key,title] in views" :key="key" type="button" :aria-pressed="view===key" @click="view=key">{{title}}</button>
          </div>
        </div>
        <ElTable :data="rows" :empty-text="loading?'正在查询…':'该范围内没有模型调用'" stripe>
          <ElTableColumn fixed :label="dimensions[by]" min-width="170" show-overflow-tooltip>
            <template #default="{row}">
              <b>{{label(row.dimension)}}</b>
              <small v-if="['key','feature'].includes(by)" class="sub">{{row.dimension}}</small>
            </template>
          </ElTableColumn>
          <ElTableColumn v-for="(title,key) in fields" :key="key" :label="title" align="right"
            :min-width="key in moneyFields?128:title.length>5?112:86">
            <template #default="{row}"><span :class="{warn:(key==='unknown_cost'||key==='unknown')&&row[key]}">{{metricValue(row,key)}}</span></template>
          </ElTableColumn>
          <ElTableColumn v-if="view==='status'" label="最后调用时间" width="180">
            <template #default="{row}">{{new Date(row.last).toLocaleString()}}</template>
          </ElTableColumn>
          <ElTableColumn v-if="['member','model','feature','request'].includes(by)" fixed="right" label="查看" width="130">
            <template #default="{row}">
              <ElButton v-if="by==='member'" link type="primary" @click="drill('member',row.dimension,'model')">按模型</ElButton>
              <ElButton v-if="by!=='request'" link type="primary" @click="drill(by,row.dimension,'request')">请求</ElButton>
              <ElButton v-else link type="primary" @click="$emit('request',row.dimension)">详情</ElButton>
            </template>
          </ElTableColumn>
        </ElTable>
        <div class="pagination">
          <small>第 {{page+1}} 页 · {{rows.length}} 条　缓存已含在输入中。{{platform?'已知成本不含预留。':''}}{{by==='model'?'切换模型时一个请求可能出现在多行。':''}}</small>
          <ElButton :disabled="loading||!page" @click="load(page-1)">上一页</ElButton>
          <ElButton :disabled="loading||rows.length<100" @click="load(page+1)">下一页</ElButton>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.report{display:grid;gap:16px;min-width:0;grid-template-columns:minmax(0,1fr);font-variant-numeric:tabular-nums}
.controls{display:flex;align-items:center;flex-wrap:wrap;gap:10px}
.controls .el-select{width:150px}
.controls .el-input{width:200px}
.controls .el-button{margin:0}
.controls .el-date-editor{flex:0 1 280px}
.panel .controls{margin-bottom:16px}
.summary{display:grid;grid-template-columns:repeat(auto-fit,minmax(176px,1fr));gap:12px}
.summary>div{padding:16px;background:white;border:1px solid #e3e9f2;border-radius:10px;overflow-wrap:anywhere}
.summary strong{display:block;font-size:21px;line-height:1.3;margin:7px 0;letter-spacing:-.4px;color:#18304e}
.summary span,small{font-size:12px;line-height:1.65;color:#60738b}
.views{display:flex;flex-wrap:wrap;gap:2px;margin-left:auto;background:#f1f4f8;padding:3px;border-radius:7px}
.views button{background:none;border:0;color:#52657f;border-radius:5px;padding:6px 12px;cursor:pointer;font-size:13px}
.views button[aria-pressed=true]{background:white;color:#145a9c;box-shadow:0 1px 3px #29496820;font-weight:600}
.views button:hover{color:#145a9c}
.warn{color:#99530b}
.panel{min-width:0}
</style>
