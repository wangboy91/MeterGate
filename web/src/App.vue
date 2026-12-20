<script setup lang="ts">
import { computed, ref, watch, onMounted } from 'vue'
import { ElAlert, ElButton, ElCheckbox, ElCheckboxGroup, ElDialog, ElForm, ElFormItem, ElInput, ElInputNumber, ElSelect, ElOption, ElSwitch, ElTable, ElTableColumn, ElTag, ElMessage } from 'element-plus'
type Row=Record<string,any>
type Admin={Username:string,Role:string,App:string,MustChange:boolean}
const person=ref<Admin|null>(null), login=ref({Username:'admin',Password:''}), passwords=ref({Current:'',Password:''})
const data=ref<Row>({revision:0,apps:{},suppliers:{},models:{},aliases:{}})
const area=ref('apps'), appId=ref(''), error=ref(''), busy=ref(false), rows=ref<Row[]>([]), query=ref('')
const modal=ref(false), modalKind=ref(''), draft=ref<Row>({}), newCode=ref(false), token=ref(''), detail=ref<Row|null>(null)
const featureId=ref(''), aliasId=ref(''), order=ref<string[]>([]), routeDirty=ref(false), wallet=ref<Row|null>(null)
const platform=computed(()=>person.value?.Role==='platform')
const app=computed(()=>data.value.apps[appId.value]||{})
const feature=computed(()=>app.value.Features?.[featureId.value])
const alias=computed(()=>data.value.aliases[aliasId.value])
const candidates=computed<string[]>(()=>alias.value?.Models?.filter((id:string)=>data.value.models[id]?.Lane===feature.value?.Lane)||[])
const currentOrder=computed<string[]>(()=>order.value.filter(id=>candidates.value.includes(id)))
const entries=(map:Row|undefined)=>Object.entries(map||{}).map(([id,value])=>({id,...value}))
const platformMenu=[['overview','运行概览'],['apps','应用管理'],['suppliers','供应商'],['models','上游模型'],['aliases','模型别名'],['administrators','后台管理员'],['activity','授权记录']]
const appMenu=[['features','应用与功能'],['keys','应用接入'],['routing','功能路由'],['billing','计费管理'],['orders','订单中心'],['members','积分中心'],['requests','用量明细'],['attempts','调用尝试'],['logs','调用日志'],['tasks','多媒体任务']]
const titles=Object.fromEntries([...platformMenu,...appMenu])
const kinds=[['chat','文本对话'],['speech','语音合成'],['transcriptions','语音转写']]
const protocols:Record<string, string[][]>={chat:[['openai-chat','OpenAI Chat Completions'],['openai-responses','OpenAI Responses'],['anthropic','Anthropic Messages'],['gemini','Gemini generateContent']],speech:[['openai-speech','OpenAI 兼容语音合成']],transcriptions:[['openai-transcriptions','OpenAI 兼容音频转写']]}
const lanes=[['free','免费'],['pass','订阅 / Token Pass'],['paid','付费']]
const nameOf=(map:Row,id:string)=>map?.[id]?.Name||id
const kindOf=(kind:string)=>kinds.find(([id])=>id===kind)?.[1]||kind
const laneOf=(lane:string)=>lanes.find(([id])=>id===lane)?.[1]||lane
const active=(v:any)=>v?'停用':'启用'
const keyList=computed(()=>entries(app.value.Keys))
const appFeatures=computed(()=>entries(app.value.Features))
const appAliases=computed(()=> (app.value.Grants||[]).map((id:string)=>({id,...data.value.aliases[id]})))
const recordPages=['orders','members','requests','attempts','logs','tasks','activity','administrators','overview']
const errorLabels:Row={configuration_changed:'配置已被修改，请刷新后重试',invalid_login:'账号或密码错误',login_required:'请重新登录',password_change_required:'请先修改初始密码',platform_required:'需要平台管理员权限',application_denied:'无权访问该应用',candidate_denied:'模型不在当前别名或通道的候选范围',alias_model_kind:'模型类型必须与别名一致',alias_denied:'应用未获此别名授权',invalid_secret:'凭证格式无效',master_key_required:'服务器尚未配置凭证加密主密钥',invalid_supplier:'请填写有效 HTTPS 地址及供应商名称',invalid_path:'请填写有效的相对 API 路径',invalid_model:'请核对模型和适配协议',invalid_cost:'请核对成本与调用预算',invalid_app:'请核对应用名称、预算和并发',invalid_feature:'请核对功能价格、预算和并发',feature_limit_exceeds_app:'功能并发不能超过应用并发',feature_order_mode_immutable:'已创建功能的订单模式固定，请新增功能',duplicate_key:'密钥已被其他应用使用',unknown_feature:'功能不存在',unknown_application:'应用不存在',password_length_10_72:'密码应为 10–72 字节',use_self_password:'请使用本人修改密码入口',id_conflict:'业务编号已存在且参数不同',not_refundable:'此订单或请求不可退款',source_unavailable:'该来源已占用、消费或冲正',invalid_body:'请检查表单数据'}
async function api(path:string,method='GET',body?:any,headers:Row={}){
  const options:RequestInit={method,credentials:'same-origin',cache:'no-store',headers:{...headers}}
  if(body!==undefined){options.headers={...options.headers,'Content-Type':'application/json'};options.body=JSON.stringify(body)}
  const response=await fetch('/admin'+path,options)
  const payload=await response.json().catch(()=>({error:'unavailable'}))
  if(!response.ok){if(response.status===401&&path!=='/login'&&path!=='/password')person.value=null;throw new Error(errorLabels[payload.error]||payload.error||'请求失败')}
  return payload
}
async function run(fn:()=>Promise<void>){if(busy.value)return;busy.value=true;error.value='';try{await fn()}catch(e){error.value=e instanceof Error?e.message:String(e);ElMessage.error(error.value)}finally{busy.value=false}}
async function refresh(){
  data.value=await api('/configuration')
  const ids=Object.keys(data.value.apps)
  if(!platform.value)appId.value=person.value!.App
  else if(!ids.includes(appId.value))appId.value=ids[0]||''
  if(!app.value.Features?.[featureId.value])featureId.value=Object.keys(app.value.Features||{})[0]||''
  if(!appAliases.value.some((v:Row)=>v.id===aliasId.value))aliasId.value=appAliases.value[0]?.id||''
  resetOrder()
}
async function enter(){
  if(person.value?.MustChange)return
  area.value=platform.value?'overview':'features';await refresh();await loadRows()
}
async function signIn(){await run(async()=>{person.value=await api('/login','POST',login.value);login.value.Password='';await enter()})}
async function logout(){await run(async()=>{await api('/logout','POST');person.value=null;data.value={revision:0,apps:{},suppliers:{},models:{},aliases:{}};appId.value='';rows.value=[];wallet.value=null;modal.value=false;token.value=''})}
async function changePassword(){await run(async()=>{await api('/password','POST',passwords.value);passwords.value={Current:'',Password:''};person.value=await api('/me');modal.value=false;await enter();ElMessage.success('密码已更新')})}
onMounted(async()=>{try{person.value=await api('/me');await enter()}catch{person.value=null}})
async function loadRows(){
  if(!recordPages.includes(area.value))return
  rows.value=[]
  if(area.value==='administrators'||area.value==='overview'||area.value==='activity')rows.value=await api('/'+area.value)
  else if(appId.value)rows.value=await api('/apps/'+enc(appId.value)+'/records/'+area.value+'?q='+enc(query.value))
}
const enc=encodeURIComponent
function go(page:string){if(busy.value)return;area.value=page;query.value='';wallet.value=null;error.value='';rows.value=[];resetOrder();void run(loadRows)}
function switchApp(id:string,enter=false){if(enter)area.value='features';appId.value=id;featureId.value=Object.keys(app.value.Features||{})[0]||'';aliasId.value=appAliases.value[0]?.id||'';query.value='';wallet.value=null;rows.value=[];resetOrder();void run(loadRows)}
function resetOrder(){const current=feature.value?.Effective?.[aliasId.value]||[];order.value=[...current.filter((id:string)=>candidates.value.includes(id)),...candidates.value.filter(id=>!current.includes(id))];routeDirty.value=false}
watch([featureId,aliasId],resetOrder)
function move(from:number,to:number){if(to<0||to>=order.value.length)return;const list=[...order.value];const id=list.splice(from,1)[0];if(id===undefined)return;list.splice(to,0,id);order.value=list;routeDirty.value=true}
function saveRoute(remove=false){void run(async()=>{await save('/apps/'+enc(appId.value)+'/routes/'+enc(featureId.value),{Alias:aliasId.value,Order:order.value,Remove:remove});ElMessage.success('调用顺序已生效')})}
async function save(path:string,value:Row,method='PUT'){const result=await api(path,method,{Revision:data.value.revision,Value:value});await refresh();return result}
function modelDefaults():Row{return {Name:'',Supplier:Object.keys(data.value.suppliers)[0]||'',Model:'',Kind:'chat',Protocol:'openai-chat',Path:'/v1/chat/completions',Lane:'free',Cap:10000,Input:0,Output:0,Disabled:false,Voices:{}}}
function open(kind:string,row?:Row){
 modalKind.value=kind;newCode.value=!row
 const base:Record<string,Row>={apps:{Name:'',Daily:1000000,UserDaily:500000,Limit:4,UserLimit:2,Disabled:false,Grants:[]},suppliers:{Name:'',BaseURL:'https://',KeyEnv:'',Secret:'',ClearCredential:false,Disabled:false},models:modelDefaults(),aliases:{Name:'',Kind:'chat',Models:[],Disabled:false},features:{Name:'',Price:0,PerK:0,Daily:app.value.Daily||100000,Limit:1,Lane:'free',Order:false,Disabled:false,Required:[]},keys:{Name:'',Finance:false,Disabled:false,Features:[],Aliases:[]},administrators:{Username:'',Role:'application',App:appId.value,Password:'',Disabled:false},wallet:{member:query.value,action:'grants',Amount:100,Reference:'',ExpiresAt:'',id:''}}
 draft.value={id:'',...base[kind],...structuredClone(JSON.parse(JSON.stringify(row||{})))}
 for(const k of ['Grants','Models','Required','Features','Aliases'])if(k in draft.value&&!draft.value[k])draft.value[k]=[]
 if(kind==='models')draft.value.voiceText=Object.entries(draft.value.Voices||{}).map(([a,b])=>a+' = '+b).join('\n')
 if(kind==='suppliers'){draft.value.Secret='';draft.value.ClearCredential=false}
 if(kind==='administrators'){draft.value.id=row?.Username||'';draft.value.Password=''}
 modal.value=true
}
function setKind(){draft.value.Protocol=protocols[draft.value.Kind]?.[0]?.[0]||'';draft.value.Path=({chat:'/v1/chat/completions',speech:'/v1/audio/speech',transcriptions:'/v1/audio/transcriptions'} as Row)[draft.value.Kind];draft.value.Models=[]}
function setProtocol(){draft.value.Path=({'openai-chat':'/v1/chat/completions','openai-responses':'/v1/responses',anthropic:'/v1/messages',gemini:'/v1beta/models/{model}:generateContent','openai-speech':'/v1/audio/speech','openai-transcriptions':'/v1/audio/transcriptions'} as Row)[draft.value.Protocol]}
function pick(keys:string[]){return Object.fromEntries(keys.map(k=>[k,draft.value[k]]))}
async function submit(){await run(async()=>{
 const d=draft.value,id=enc(d.id),base='/apps/'+enc(appId.value),kind=modalKind.value
 if(kind==='password'){return}
 if(kind==='apps')await save('/platform/apps/'+id,pick(['Name','Daily','UserDaily','Limit','UserLimit','Disabled','Grants']))
 if(kind==='suppliers')await save('/platform/suppliers/'+id,pick(['Name','BaseURL','KeyEnv','Secret','ClearCredential','Disabled']))
 if(kind==='models'){
  const voices=Object.fromEntries(String(d.voiceText||'').split('\n').filter(x=>x.trim()).map(line=>{const i=line.indexOf('=');if(i<1||!line.slice(i+1).trim())throw Error('音色格式为 别名 = 厂商音色');return [line.slice(0,i).trim(),line.slice(i+1).trim()]}))
  await save('/platform/models/'+id,{...pick(['Name','Supplier','Model','Kind','Protocol','Path','Lane','Cap','Input','Output','Disabled']),Voices:voices})
 }
 if(kind==='aliases')await save('/platform/aliases/'+id,pick(['Name','Kind','Models','Disabled']))
 if(kind==='features')await save(base+'/features/'+id,pick(['Name','Price','PerK','Order','Required','Daily','Limit','Lane','Disabled']))
 if(kind==='keys'){
  const result=await save(base+'/keys'+(newCode.value?'':'/'+id),pick(['Name','Finance','Disabled','Features','Aliases']),newCode.value?'POST':'PUT')
  if(result.token){token.value=result.token}
 }
 if(kind==='administrators'){await api('/administrators/'+id,'PUT',pick(['Role','App','Password','Disabled']));await loadRows()}
 if(kind==='log-policy'){await save(base+'/log-policy',{Policy:d.Policy,Rules:d.Rules})}
 if(kind==='wallet'){await api(base+'/wallet/'+enc(d.member)+'/'+d.action,'POST',pick(['Amount','Reference','ExpiresAt']),{'Idempotency-Key':d.id});await loadRows();wallet.value=await api(base+'/wallet/'+enc(d.member))}
 modal.value=false;ElMessage.success('已保存')
})}
function viewWallet(member:string){query.value=member;void run(async()=>{wallet.value=await api('/apps/'+enc(appId.value)+'/wallet/'+enc(member))})}
async function copy(value:string){try{await navigator.clipboard.writeText(value);ElMessage.success('已复制')}catch{ElMessage.warning('请手动复制')}}
function editLogs(){draft.value={Policy:JSON.parse(JSON.stringify(app.value.LogPolicy||{Mode:'stats',Days:7})),Rules:JSON.parse(JSON.stringify(app.value.LogRules||[]))};modalKind.value='log-policy';modal.value=true}
function addRule(){draft.value.Rules.push({Feature:appFeatures.value[0]?.id||'',Alias:appAliases.value[0]?.id||'',Policy:{Mode:'stats',Days:7}})}
function showLog(id:string){void run(async()=>{detail.value=await api('/apps/'+enc(appId.value)+'/logs/'+enc(id));modalKind.value='log-detail';modal.value=true})}
const logModes=[['off','关闭'],['stats','仅统计'],['content','统计与内容']]
const recordColumns:Record<string,string>={app:'应用',requests:'请求数',review:'待核对',id:'编号',parent:'订单号',member:'外部用户',feature:'功能',modality:'类型',state:'状态',points:'积分',provider:'上游连接',model:'实际模型',lane:'通道',status:'HTTP',input:'输入计量',output:'输出计量',cost:'估算成本（微美元）',reserved:'预算占用',created:'时间',balance:'可用积分',lots:'批次数',actor:'操作人',action:'操作',target:'对象',revision:'版本',Username:'账号',Role:'身份',App:'所属应用',Disabled:'停用',MustChange:'待改密',seq:'流水号',event:'事件',alias:'模型别名',mode:'记录方式',expires:'过期时间'}
function display(key:string,value:any){if(value===null||value===undefined)return '—';if(key==='Role')return value==='platform'?'平台管理员':'应用管理员';if(typeof value==='boolean')return value?'是':'否';if(key==='created')return new Date(value).toLocaleString();if(key==='lane')return laneOf(value);return value}
</script>

<template>
<div v-if="!person||person.MustChange" class="auth">
  <div class="auth-card">
    <div class="brand"><span class="logo">M.</span><div><b>MeterGate</b><small>企业智能体网关</small></div></div>
    <h1>{{person?'设置新密码':'登录管理后台'}}</h1>
    <ElForm v-if="!person" label-position="top" @submit.prevent="signIn"><ElFormItem label="管理员账号"><ElInput v-model="login.Username" autocomplete="username"/></ElFormItem><ElFormItem label="密码"><ElInput type="password" v-model="login.Password" autocomplete="current-password" show-password/></ElFormItem><ElButton type="primary" native-type="submit" :loading="busy">登录</ElButton></ElForm>
    <ElForm v-else label-position="top" @submit.prevent="changePassword"><ElFormItem label="当前密码"><ElInput type="password" v-model="passwords.Current"/></ElFormItem><ElFormItem label="新密码"><ElInput type="password" v-model="passwords.Password"/></ElFormItem><ElButton type="primary" native-type="submit" :loading="busy">更新密码</ElButton><ElButton @click="logout">退出</ElButton></ElForm>
    <ElAlert v-if="error" :title="error" type="error" :closable="false"/>
  </div>
</div>
<div v-else class="shell">
  <aside class="sidebar">
    <div class="brand"><span class="logo">M.</span><div><b>MeterGate</b><small>企业智能体网关</small></div></div>
    <nav>
      <template v-if="platform"><p>平台管理</p><button v-for="[id,name] in platformMenu" :key="id" :class="{selected:area===id}" @click="go(id)"><span class="nav-icon">▤</span>{{name}}</button></template>
      <p>应用工作区</p>
      <ElSelect v-if="platform" :model-value="appId" placeholder="选择应用" class="workspace" @change="switchApp"><ElOption v-for="a in entries(data.apps)" :key="a.id" :label="a.Name" :value="a.id"/></ElSelect>
      <div v-else class="workspace-name">{{app.Name||appId}}</div>
      <button v-for="[id,name] in appMenu" :key="id" :class="{selected:area===id}" :disabled="!appId" @click="go(id)"><span class="nav-icon">▤</span>{{name}}</button>
    </nav>
    <div class="account"><div class="avatar">{{platform?'平':'应'}}</div><div><b>{{person.Username}}</b><small>{{platform?'平台管理员':'应用管理员'}}</small><button class="link" @click="modalKind='password';modal=true">修改密码</button></div><button class="link exit" @click="logout">退出</button></div>
  </aside>
  <div class="main-wrap">
    <header><span>{{platformMenu.some(([id])=>id===area)?'平台管理':app.Name||'应用工作区'}}　/　<b>{{titles[area]}}</b></span><ElTag size="small" type="info">{{platform?'平台管理员':'应用管理员'}}</ElTag></header>
    <main>
      <div class="heading"><h1>{{titles[area]}}</h1><div class="actions">
        <ElButton @click="run(async()=>{await refresh();await loadRows()})" :loading="busy">刷新</ElButton>
        <ElButton v-if="['apps','suppliers','models','aliases','administrators','features','keys'].includes(area)" type="primary" @click="open(area)">＋ {{({apps:'新增应用',suppliers:'新增供应商',models:'新增模型',aliases:'新增别名',administrators:'新增管理员',features:'新增功能',keys:'创建 Key'} as Row)[area]}}</ElButton>
        <ElButton v-if="area==='logs'" type="primary" @click="editLogs">日志设置</ElButton>
 <ElButton v-if="area==='members'" type="primary" @click="open('wallet')">＋ 记录积分</ElButton>
      </div></div>
      <ElAlert v-if="error" :title="error" type="error" :closable="false" class="alert"/>
      <section v-if="area==='apps'" class="panel"><ElTable :data="entries(data.apps)">
        <ElTableColumn label="应用" min-width="180"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn>
        <ElTableColumn label="已授权别名"><template #default="{row}">{{row.Grants?.length||0}}</template></ElTableColumn><ElTableColumn label="并发限制" prop="Limit"/><ElTableColumn label="状态"><template #default="{row}"><ElTag :type="row.Disabled?'info':'success'">{{active(row.Disabled)}}</ElTag></template></ElTableColumn>
        <ElTableColumn label="操作" min-width="180"><template #default="{row}"><ElButton link type="primary" @click="switchApp(row.id,true)">进入应用</ElButton><ElButton link type="primary" @click="open('apps',row)">编辑 / 授权</ElButton></template></ElTableColumn>
      </ElTable></section>
      <section v-else-if="area==='suppliers'" class="panel"><ElTable :data="entries(data.suppliers)">
        <ElTableColumn label="供应商" min-width="150"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn><ElTableColumn label="Base URL" prop="BaseURL" min-width="240" show-overflow-tooltip/><ElTableColumn label="凭证"><template #default="{row}"><ElTag :type="row.HasCredential?'success':'warning'">{{row.HasCredential?'已配置':'未配置'}}</ElTag></template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}">{{active(row.Disabled)}}</template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="open('suppliers',row)">编辑凭证</ElButton></template></ElTableColumn>
      </ElTable></section>
      <section v-else-if="area==='models'" class="panel"><ElTable :data="entries(data.models)">
        <ElTableColumn label="模型" min-width="200"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.Model}}</small></template></ElTableColumn><ElTableColumn label="供应商" prop="SupplierName" min-width="150"/><ElTableColumn label="类型"><template #default="{row}">{{kindOf(row.Kind)}}</template></ElTableColumn><ElTableColumn label="协议" prop="Protocol" min-width="150"/><ElTableColumn label="通道"><template #default="{row}">{{laneOf(row.Lane)}}</template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}"><ElTag :type="row.Available?'success':'info'">{{row.Available?'可用':'不可用'}}</ElTag></template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="open('models',row)">编辑</ElButton></template></ElTableColumn>
      </ElTable></section>
      <section v-else-if="area==='aliases'" class="panel"><ElTable :data="entries(data.aliases)">
        <ElTableColumn label="模型别名" min-width="170"><template #default="{row}"><b>{{row.id}}</b><small class="sub">{{row.Name}}</small></template></ElTableColumn><ElTableColumn label="类型"><template #default="{row}">{{kindOf(row.Kind)}}</template></ElTableColumn><ElTableColumn label="候选模型" min-width="280"><template #default="{row}"><div class="tags"><ElTag v-for="id in (row.Models||[])" :key="id" type="info">{{data.models[id]?.SupplierName}} / {{nameOf(data.models,id)}}</ElTag></div></template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}">{{active(row.Disabled)}}</template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="open('aliases',row)">绑定模型</ElButton></template></ElTableColumn>
      </ElTable></section>
      <section v-else-if="area==='features'||area==='billing'" class="panel"><ElTable :data="appFeatures">
        <ElTableColumn label="功能" min-width="180"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn><ElTableColumn label="计费方式"><template #default="{row}">{{row.Order?'组合订单':row.PerK?'按用量':'固定价'}}</template></ElTableColumn><ElTableColumn label="预扣积分" prop="Price"/><ElTableColumn label="千单位费率" prop="PerK"/><ElTableColumn label="通道"><template #default="{row}">{{laneOf(row.Lane)}}</template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}">{{active(row.Disabled)}}</template></ElTableColumn><ElTableColumn label="操作" min-width="160"><template #default="{row}"><ElButton link type="primary" @click="open('features',row)">编辑</ElButton><ElButton link type="primary" @click="featureId=row.id;go('routing')">功能路由</ElButton></template></ElTableColumn>
      </ElTable></section>
      <template v-else-if="area==='routing'">
        <section class="routing-picker"><div><label>业务功能</label><ElSelect v-model="featureId" placeholder="选择功能"><ElOption v-for="f in appFeatures" :key="f.id" :label="f.Name+' · '+f.id" :value="f.id"/></ElSelect></div><div><label>公开模型别名</label><ElSelect v-model="aliasId" placeholder="选择模型"><ElOption v-for="a in appAliases" :key="a.id" :label="a.Name+' · '+a.id" :value="a.id"/></ElSelect></div></section>
        <section class="panel" v-if="feature&&alias">
          <div class="panel-head"><h2>上游调用顺序</h2><div class="actions"><ElButton @click="modalKind='contract';modal=true">调用参数</ElButton><ElButton v-if="feature.Routes?.[aliasId]!==undefined" @click="saveRoute(true)" :disabled="busy">解除功能绑定</ElButton><ElButton type="primary" @click="saveRoute()" :disabled="busy||!currentOrder.length||(!routeDirty&&feature.Routes?.[aliasId]!==undefined)">{{feature.Routes?.[aliasId]!==undefined?'保存顺序':'启用调用'}}</ElButton></div></div>
          <ElTable :data="currentOrder.map(id=>({id,...data.models[id]}))"><ElTableColumn type="index" label="顺序" width="90"/><ElTableColumn label="供应商" prop="SupplierName" min-width="150"/><ElTableColumn label="实际模型" prop="Model" min-width="220"/><ElTableColumn label="状态" width="105"><template #default="{row}"><ElTag :type="row.Available?'success':'info'">{{row.Available?'可用':'不可用'}}</ElTag></template></ElTableColumn><ElTableColumn label="调整" width="210"><template #default="{$index}"><ElButton link type="primary" :disabled="$index===0" @click="move($index,0)">置顶</ElButton><ElButton link type="primary" :disabled="$index===0" @click="move($index,$index-1)">上移</ElButton><ElButton link type="primary" :disabled="$index===currentOrder.length-1" @click="move($index,$index+1)">下移</ElButton></template></ElTableColumn></ElTable>
        </section><div v-else class="panel empty">请选择已授权的别名与业务功能。</div>
      </template>
      <section v-else-if="area==='keys'" class="panel"><ElTable :data="keyList"><ElTableColumn label="Key" min-width="180"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn><ElTableColumn label="权限"><template #default="{row}">{{row.Finance?'财务':'模型调用'}}</template></ElTableColumn><ElTableColumn label="功能范围"><template #default="{row}">{{row.Features?.join('、')||'全部'}}</template></ElTableColumn><ElTableColumn label="别名范围"><template #default="{row}">{{row.Aliases?.join('、')||'全部授权'}}</template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}">{{active(row.Disabled)}}</template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="open('keys',row)">管理</ElButton></template></ElTableColumn></ElTable></section>
      <template v-else>
        <div v-if="['orders','members','requests','attempts','logs','tasks'].includes(area)" class="filter"><ElInput v-model="query" placeholder="输入用户 ID / 请求号 / 订单号" clearable @keyup.enter="run(loadRows)"/><ElButton @click="run(loadRows)">查询</ElButton><ElButton v-if="area==='members'&&query" @click="viewWallet(query)">查询钱包</ElButton></div>
        <div v-if="area==='overview'" class="stats"><div><small>应用总数</small><strong>{{Object.keys(data.apps).length}}</strong></div><div><small>今日调用</small><strong>{{rows.reduce((n,r)=>n+Number(r.requests||0),0)}}</strong></div><div><small>待核对</small><strong>{{rows.reduce((n,r)=>n+Number(r.review||0),0)}}</strong></div><div><small>今日估算成本（美元）</small><strong>{{(rows.reduce((n,r)=>n+Number(r.cost||0),0)/1000000).toFixed(4)}}</strong></div></div>
        <section class="panel"><ElTable :data="rows" empty-text="暂无记录">
          <ElTableColumn v-for="key in Object.keys(rows[0]||{})" :key="key" :label="recordColumns[key]||key" :min-width="key==='created'?170:115" show-overflow-tooltip><template #default="{row}">{{display(key,row[key])}}</template></ElTableColumn>
          <ElTableColumn v-if="area==='administrators'||area==='members'||area==='logs'" label="操作" min-width="90"><template #default="{row}"><ElButton v-if="area==='administrators'" link type="primary" :disabled="row.Username===person.Username" @click="open('administrators',row)">管理</ElButton><ElButton v-else-if="area==='logs'" link type="primary" @click="showLog(row.id)">详情</ElButton><ElButton v-else link type="primary" @click="viewWallet(row.member)">详情</ElButton></template></ElTableColumn>
        </ElTable></section>
        <section v-if="wallet&&area==='members'" class="panel wallet"><div class="panel-head"><h2>{{query}}　可用积分 {{wallet.balance}}</h2><ElButton @click="open('wallet')">充值 / 退款 / 冲正</ElButton></div><ElTable :data="wallet.events||[]"><ElTableColumn label="编号" prop="id"/><ElTableColumn label="事件" prop="event"/><ElTableColumn label="积分" prop="points"/><ElTableColumn label="时间" prop="created"/></ElTable></section>
      </template>
    </main>
  </div>
</div>

<ElDialog v-model="modal" :title="modalKind==='password'?'修改密码':modalKind==='contract'?'调用参数':modalKind==='wallet'?'积分操作':modalKind==='log-policy'?'日志设置':modalKind==='log-detail'?'请求与返回内容':(newCode?'新增':'编辑')+(titles[modalKind]||'') " width="min(680px, 94vw)" destroy-on-close>
  <ElForm v-if="modalKind==='password'" label-position="top" @submit.prevent="changePassword"><ElFormItem label="当前密码"><ElInput type="password" v-model="passwords.Current" show-password/></ElFormItem><ElFormItem label="新密码"><ElInput type="password" v-model="passwords.Password" show-password/></ElFormItem><ElButton type="primary" native-type="submit" :loading="busy">保存</ElButton></ElForm>
  <div v-else-if="modalKind==='contract'"><pre>{{alias?.Kind==='chat'?'POST /v1/chat/completions':alias?.Kind==='speech'?'POST /v1/audio/speech':'POST /v1/audio/transcriptions'}}
Authorization: Bearer &lt;应用 Key&gt;
X-Feature-Code: {{featureId}}
X-External-User-Id: &lt;外部用户 ID&gt;
Idempotency-Key: &lt;业务请求号&gt;
model: "{{aliasId}}"</pre><ElButton @click="modal=false">关闭</ElButton></div>
  <div v-else-if="modalKind==='log-detail'"><p>记录方式 {{detail?.mode}}　保留至 {{display('created',detail?.expires)}}</p><h2 class="detail-title">请求内容</h2><pre>{{detail?.request||'未记录正文'}}</pre><h2 class="detail-title">返回内容</h2><pre>{{detail?.response||'未记录正文'}}</pre></div>
  <ElForm v-else-if="modalKind==='log-policy'" label-position="top" @submit.prevent="submit">
    <div class="form-grid"><ElFormItem label="默认记录方式"><ElSelect v-model="draft.Policy.Mode"><ElOption v-for="[id,name] in logModes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem><ElFormItem label="保留天数"><ElInputNumber v-model="draft.Policy.Days" :min="1" :max="365"/></ElFormItem></div>
    <div class="panel-head"><h2>组合规则</h2><ElButton @click="addRule">＋ 新增规则</ElButton></div>
    <div v-for="(rule,i) in draft.Rules" :key="i" class="form-grid rule">
      <ElFormItem label="功能"><ElSelect v-model="rule.Feature"><ElOption v-for="f in appFeatures" :key="f.id" :label="f.Name" :value="f.id"/></ElSelect></ElFormItem>
      <ElFormItem label="模型别名"><ElSelect v-model="rule.Alias"><ElOption v-for="a in appAliases" :key="a.id" :label="a.id" :value="a.id"/></ElSelect></ElFormItem>
      <ElFormItem label="记录方式"><ElSelect v-model="rule.Policy.Mode"><ElOption v-for="[id,name] in logModes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
      <ElFormItem label="保留天数"><ElInputNumber v-model="rule.Policy.Days" :min="1" :max="365"/></ElFormItem>
      <ElButton link type="danger" @click="draft.Rules.splice(i,1)">移除此规则</ElButton>
    </div>
    <div class="dialog-actions"><ElButton @click="modal=false">取消</ElButton><ElButton type="primary" native-type="submit" :loading="busy">保存</ElButton></div>
  </ElForm>
  <ElForm v-else label-position="top" @submit.prevent="submit">
    <div class="form-grid">
      <ElFormItem v-if="modalKind!=='keys'&&modalKind!=='wallet'" :label="modalKind==='administrators'?'管理员账号':'编码'"><ElInput v-model="draft.id" :disabled="!newCode" placeholder="稳定英文编码"/></ElFormItem>
      <ElFormItem v-if="!['administrators','wallet'].includes(modalKind)" label="名称"><ElInput v-model="draft.Name" :disabled="draft.Legacy"/></ElFormItem>
      <template v-if="modalKind==='suppliers'"><ElFormItem class="wide" label="接入 Base URL"><ElInput v-model="draft.BaseURL" placeholder="https://ai-gateway.vercel.sh"/></ElFormItem><ElFormItem class="wide" label="上游 API Key（留空保留）"><ElInput v-model="draft.Secret" type="password" show-password autocomplete="new-password"/></ElFormItem><ElFormItem label="凭证环境变量（可选）"><ElInput v-model="draft.KeyEnv"/></ElFormItem><ElFormItem label="清除凭证"><ElSwitch v-model="draft.ClearCredential"/></ElFormItem></template>
      <template v-if="modalKind==='models'">
        <ElFormItem label="供应商"><ElSelect v-model="draft.Supplier"><ElOption v-for="s in entries(data.suppliers)" :key="s.id" :label="s.Name" :value="s.id"/></ElSelect></ElFormItem><ElFormItem label="实际模型标识"><ElInput v-model="draft.Model"/></ElFormItem>
        <ElFormItem label="模型类型"><ElSelect v-model="draft.Kind" :disabled="!newCode" @change="setKind"><ElOption v-for="[id,name] in kinds" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
        <ElFormItem label="标准协议"><ElSelect v-model="draft.Protocol" @change="setProtocol"><ElOption v-for="[id,name] in protocols[draft.Kind]||[]" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
        <ElFormItem class="wide" label="请求路径"><ElInput v-model="draft.Path"/></ElFormItem><ElFormItem label="通道"><ElSelect v-model="draft.Lane"><ElOption v-for="[id,name] in lanes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
        <ElFormItem label="单次成本预留（微美元）"><ElInputNumber v-model="draft.Cap" :min="1"/></ElFormItem><ElFormItem label="输入费率 / 千单位（微美元）"><ElInputNumber v-model="draft.Input" :min="0"/></ElFormItem><ElFormItem label="输出费率 / 千单位（微美元）"><ElInputNumber v-model="draft.Output" :min="0"/></ElFormItem><ElFormItem v-if="draft.Kind==='speech'" class="wide" label="通用音色映射（每行 别名 = 厂商音色）"><ElInput v-model="draft.voiceText" type="textarea" :rows="4"/></ElFormItem>
      </template>
      <template v-if="modalKind==='aliases'"><ElFormItem label="模型类型"><ElSelect v-model="draft.Kind" :disabled="!newCode" @change="draft.Models=[]"><ElOption v-for="[id,name] in kinds" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem><ElFormItem class="wide" label="绑定上游模型"><ElCheckboxGroup v-model="draft.Models" class="choices"><ElCheckbox v-for="m in entries(data.models).filter(x=>x.Kind===draft.Kind)" :key="m.id" :value="m.id">{{m.SupplierName}} / {{m.Model}} · {{laneOf(m.Lane)}}</ElCheckbox></ElCheckboxGroup></ElFormItem></template>
      <template v-if="modalKind==='apps'"><ElFormItem label="应用并发"><ElInputNumber v-model="draft.Limit" :min="1"/></ElFormItem><ElFormItem label="用户并发"><ElInputNumber v-model="draft.UserLimit" :min="1"/></ElFormItem><ElFormItem label="应用日预算（微美元）"><ElInputNumber v-model="draft.Daily" :min="1"/></ElFormItem><ElFormItem label="用户日预算（微美元）"><ElInputNumber v-model="draft.UserDaily" :min="1"/></ElFormItem><ElFormItem class="wide" label="模型别名授权"><ElCheckboxGroup v-model="draft.Grants" class="choices"><ElCheckbox v-for="a in entries(data.aliases)" :key="a.id" :value="a.id">{{a.id}} · {{a.Name}}</ElCheckbox></ElCheckboxGroup></ElFormItem></template>
      <template v-if="modalKind==='features'"><ElFormItem label="计费方式"><ElSelect v-model="draft.Order" :disabled="!newCode"><ElOption label="单次调用" :value="false"/><ElOption label="组合订单" :value="true"/></ElSelect></ElFormItem><ElFormItem label="预扣 / 固定积分"><ElInputNumber v-model="draft.Price" :min="0"/></ElFormItem><ElFormItem v-if="!draft.Order" label="每千计量单位积分（0 为固定价）"><ElInputNumber v-model="draft.PerK" :min="0"/></ElFormItem><ElFormItem label="功能并发"><ElInputNumber v-model="draft.Limit" :min="1"/></ElFormItem><ElFormItem v-if="platform" label="通道"><ElSelect v-model="draft.Lane"><ElOption v-for="[id,name] in lanes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem><ElFormItem v-if="platform" label="功能日预算（微美元）"><ElInputNumber v-model="draft.Daily" :min="1"/></ElFormItem><ElFormItem v-if="draft.Order" class="wide" label="必需交付步骤"><ElCheckboxGroup v-model="draft.Required"><ElCheckbox v-for="[id,name] in kinds" :key="id" :value="id">{{name}}</ElCheckbox></ElCheckboxGroup></ElFormItem></template>
      <template v-if="modalKind==='keys'&&!draft.Legacy"><ElFormItem label="用途"><ElSelect v-model="draft.Finance" :disabled="!newCode"><ElOption label="模型调用" :value="false"/><ElOption label="财务操作" :value="true"/></ElSelect></ElFormItem><ElFormItem v-if="!draft.Finance" class="wide" label="功能范围（未选表示全部）"><ElCheckboxGroup v-model="draft.Features"><ElCheckbox v-for="f in appFeatures" :key="f.id" :value="f.id">{{f.Name}}</ElCheckbox></ElCheckboxGroup></ElFormItem><ElFormItem v-if="!draft.Finance" class="wide" label="别名范围（未选表示全部授权）"><ElCheckboxGroup v-model="draft.Aliases"><ElCheckbox v-for="a in appAliases" :key="a.id" :value="a.id">{{a.id}}</ElCheckbox></ElCheckboxGroup></ElFormItem></template>
      <template v-if="modalKind==='administrators'"><ElFormItem label="身份"><ElSelect v-model="draft.Role"><ElOption label="平台管理员" value="platform"/><ElOption label="应用管理员" value="application"/></ElSelect></ElFormItem><ElFormItem v-if="draft.Role==='application'" label="所属应用"><ElSelect v-model="draft.App"><ElOption v-for="a in entries(data.apps)" :key="a.id" :label="a.Name" :value="a.id"/></ElSelect></ElFormItem><ElFormItem class="wide" label="初始 / 重置密码（留空保持原密码）"><ElInput v-model="draft.Password" type="password" show-password/></ElFormItem></template>
      <template v-if="modalKind==='wallet'"><ElFormItem label="外部用户 ID"><ElInput v-model="draft.member"/></ElFormItem><ElFormItem label="业务流水号（唯一）"><ElInput v-model="draft.id"/></ElFormItem><ElFormItem label="操作"><ElSelect v-model="draft.action"><ElOption label="充值 / 发放" value="grants"/><ElOption label="消费退款" value="refunds"/><ElOption label="充值冲正" value="reversals"/></ElSelect></ElFormItem><ElFormItem v-if="draft.action==='grants'" label="积分数量"><ElInputNumber v-model="draft.Amount" :min="1"/></ElFormItem><ElFormItem v-if="draft.action==='grants'" class="wide" label="有效期（RFC3339，可选）"><ElInput v-model="draft.ExpiresAt" placeholder="2027-12-31T23:59:59+08:00"/></ElFormItem><ElFormItem v-else label="原业务编号"><ElInput v-model="draft.Reference"/></ElFormItem></template>
      <ElFormItem v-if="modalKind!=='wallet'" label="停用"><ElSwitch v-model="draft.Disabled"/></ElFormItem>
    </div>
    <div class="dialog-actions"><ElButton @click="modal=false">取消</ElButton><ElButton type="primary" native-type="submit" :loading="busy">保存</ElButton></div>
  </ElForm>
</ElDialog>
<ElDialog :model-value="!!token" title="应用 Key" width="min(600px, 94vw)" :show-close="false"><p>请保存此密钥，关闭后无法再次查看。</p><ElInput :model-value="token" readonly/><div class="dialog-actions"><ElButton @click="copy(token)">复制</ElButton><ElButton type="primary" @click="token=''">已保存</ElButton></div></ElDialog>
</template>

<style>
:root{font-family:system-ui,-apple-system,"Segoe UI",Arial,sans-serif;color:#1c304a;background:#f4f6f8;font-size:14px;--el-color-primary:#315fa8}
*{box-sizing:border-box}body{margin:0}button{font:inherit}h1,h2,p{margin:0}.shell{display:flex;min-height:100vh}.sidebar{width:224px;flex:none;position:sticky;top:0;height:100vh;background:#f9fafc;border-right:1px solid #dbe3ed;display:flex;flex-direction:column;padding:24px 12px 12px}.brand{display:flex;gap:11px;align-items:center;padding:0 8px 22px}.logo{display:grid;place-items:center;width:37px;height:37px;background:#244b84;color:white;border-radius:10px;font-size:20px;font-weight:800}.brand b{font-size:18px;letter-spacing:-.5px}.brand small,.account small{display:block;color:#8192a6;font-size:12px;margin-top:2px}.sidebar nav{overflow:auto;flex:1}.sidebar nav p{font-size:12px;color:#647892;margin:18px 11px 7px;font-weight:600}.sidebar nav button{display:flex;align-items:center;gap:11px;width:100%;background:none;border:0;text-align:left;color:#304661;border-radius:7px;padding:11px 12px;cursor:pointer}.sidebar nav button.selected{background:#e4edf9;color:#24589f;font-weight:700}.sidebar nav button:hover:not(:disabled){background:#eef3f9}.sidebar nav button:disabled{opacity:.4;cursor:default}.nav-icon{color:#6781a3}.workspace{margin:0 5px 8px;width:calc(100% - 10px)}.workspace-name{padding:11px;color:#315fa8;font-weight:700}.account{border-top:1px solid #dbe3ed;display:flex;gap:9px;padding:13px 3px 2px;align-items:center}.avatar{background:#e7edf5;border-radius:50%;width:33px;height:33px;display:grid;place-items:center}.account b{font-size:13px}.link{border:0;background:transparent;color:#315fa8;font-size:12px;cursor:pointer;padding:3px 0}.exit{margin-left:auto}.main-wrap{min-width:0;flex:1}.main-wrap header{height:68px;background:white;border-bottom:1px solid #e0e6ef;display:flex;align-items:center;justify-content:space-between;gap:12px;padding:0 34px;color:#74869e;font-size:13px}.main-wrap header b{color:#243b56}main{max-width:1460px;margin:auto;padding:30px 34px 70px}.heading,.panel-head{display:flex;justify-content:space-between;align-items:center;gap:12px}.heading{margin-bottom:24px}h1{font-size:25px;line-height:1.4;color:#172e48;letter-spacing:-.6px}h2{font-size:16px}.actions{display:flex;gap:5px;flex-wrap:wrap}.panel{background:white;border:1px solid #dce4ed;border-radius:12px;overflow:hidden;padding:18px 20px;margin-bottom:18px;box-shadow:0 3px 14px #263b5010}.panel-head{margin-bottom:15px}.sub{display:block;color:#70839c;font-size:12px;margin-top:4px}.tags{display:flex;gap:6px;flex-wrap:wrap}.routing-picker{display:grid;grid-template-columns:1fr 1fr;gap:16px;margin-bottom:22px}.routing-picker label{display:block;color:#4b637f;font-weight:600;margin-bottom:8px}.routing-picker .el-select{width:100%}.form-grid{display:grid;grid-template-columns:1fr 1fr;gap:0 18px}.form-grid .wide{grid-column:1/-1}.form-grid .el-input-number,.form-grid .el-select{width:100%}.choices{display:flex;flex-direction:column;max-height:245px;overflow:auto}.dialog-actions{display:flex;justify-content:flex-end;gap:8px;margin-top:18px}.filter{display:flex;gap:8px;margin-bottom:18px;max-width:600px}.alert{margin-bottom:15px}.stats{display:grid;grid-template-columns:repeat(4,1fr);gap:14px;margin-bottom:18px}.stats div{background:white;border:1px solid #dce4ed;border-radius:10px;padding:18px}.stats small{color:#7287a0;display:block}.stats strong{font-size:28px;display:block;margin-top:10px;color:#183f72}.detail-title{margin-top:18px}.rule{border-bottom:1px solid #dde4ee;padding:10px 0}.empty{padding:40px;text-align:center;color:#75859b}.auth{min-height:100vh;display:grid;place-items:center;background:#eef3f9}.auth-card{width:min(430px,92vw);background:white;padding:36px;border:1px solid #dce4ed;border-radius:15px;box-shadow:0 14px 48px #203b6215}.auth-card h1{margin-bottom:22px}.auth-card .el-alert{margin-top:18px}pre{white-space:pre-wrap;background:#edf3fc;color:#244b84;padding:18px;border-radius:8px;line-height:1.8}.el-table th.el-table__cell{background:#f5f8fc;color:#536a85}.el-table td.el-table__cell{padding:12px 0}.el-dialog__body{max-height:76vh;overflow:auto}
@media(max-width:900px){.sidebar{width:185px}main{padding:24px 18px}.main-wrap header{padding:0 18px}.stats{grid-template-columns:1fr 1fr}.heading{align-items:flex-start;flex-wrap:wrap}.form-grid{gap:0 12px}}
@media(max-width:640px){.shell{display:block}.sidebar{position:static;width:100%;height:auto}.sidebar nav{display:flex;flex-wrap:wrap}.sidebar nav p,.workspace,.workspace-name{width:100%}.sidebar nav button{width:auto;padding:8px 10px}.account{margin-top:7px}.brand{padding-bottom:8px}.routing-picker,.form-grid{grid-template-columns:1fr}.panel-head{flex-wrap:wrap}.panel{padding:12px}.main-wrap header{height:auto;padding:12px 18px}}
</style>
