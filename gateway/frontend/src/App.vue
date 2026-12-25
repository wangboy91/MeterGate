<script setup lang="ts">
import { computed, ref, watch, onMounted } from 'vue'
import UsageReport from './views/UsageReport.vue'
import { createAdminApi, errorLabels } from './api/admin'
import { ElDatePicker, ElAlert, ElButton, ElCheckbox, ElCheckboxGroup, ElDialog, ElForm, ElFormItem, ElInput, ElInputNumber, ElSelect, ElOption, ElSwitch, ElTable, ElTableColumn, ElTag, ElMessage } from 'element-plus'
type Row=Record<string,any>
type Admin={Username:string,Role:string,App:string,MustChange:boolean}
const person=ref<Admin|null>(null), login=ref({Username:'admin',Password:''}), passwords=ref({Current:'',Password:''})
const data=ref<Row>({revision:0,apps:{},suppliers:{},models:{},aliases:{}})
const area=ref('apps'), appId=ref(''), error=ref(''), busy=ref(false), rows=ref<Row[]>([]), query=ref('')
const page=ref(0)
const modal=ref(false), modalKind=ref(''), draft=ref<Row>({}), newCode=ref(false), token=ref(''), detail=ref<Row|null>(null)
const featureId=ref(''), aliasId=ref(''), order=ref<string[]>([]), routeDirty=ref(false)
const recent=ref<Row[]>([]), connectionAlias=ref('')
const invocation=ref({key:'',auth:'application',useJWT:false,session:'',member:'',id:'',prompt:'',payload:'',stream:true,maxTokens:128}), invocationResult=ref(''), invocationText=ref('')
const platform=computed(()=>person.value?.Role==='platform')
const app=computed(()=>data.value.apps[appId.value]||{})
const feature=computed(()=>app.value.Features?.[featureId.value])
const alias=computed(()=>data.value.aliases[aliasId.value])
const candidates=computed<string[]>(()=>alias.value?.Models?.filter((id:string)=>[feature.value?.Lane,...(feature.value?.FallbackLanes||[])].includes(data.value.models[id]?.Lane))||[])
const currentOrder=computed<string[]>(()=>order.value.filter(id=>candidates.value.includes(id)))
const entries=(map:Row|undefined)=>Object.entries(map||{}).map(([id,value])=>({id,...value}))
const platformMenu=[['overview','运行概览'],['apps','应用管理'],['connections','模型管理'],['suppliers','供应商'],['models','上游模型'],['aliases','模型别名'],['administrators','后台管理员'],['activity','授权记录']]
const appMenu=[['features','应用与功能'],['keys','接入授权'],['routing','功能路由'],['usage','会员用量'],['requests','请求明细'],['attempts','调用尝试'],['logs','调用日志'],['tasks','多媒体任务']]
const titles=Object.fromEntries([...platformMenu,...appMenu,['usage','会员用量与成本']])
const kinds=[['chat','文本对话'],['speech','语音合成'],['transcriptions','语音转写'],['image','图片生成'],['video','视频生成']]
const protocols:Record<string, string[][]>={chat:[['openai-chat','OpenAI Chat Completions'],['openai-responses','OpenAI Responses'],['anthropic','Anthropic Messages'],['gemini','Gemini generateContent']],speech:[['openai-speech','OpenAI 兼容语音合成'],['volc-speech','火山语音 HTTP Chunked'],['ali-speech','阿里 Qwen TTS']],transcriptions:[['openai-transcriptions','OpenAI 兼容音频转写']],image:[['volc-image','火山 Seedream'],['ali-image','阿里 Wan 异步生图'],['openai-image','OpenAI 兼容生图']],video:[['volc-video','火山 Seedance'],['ali-video','阿里 Wan 视频']]}
const lanes=[['free','免费'],['pass','订阅 / Token Pass'],['paid','付费']]
const nameOf=(map:Row,id:string)=>map?.[id]?.Name||id
const kindOf=(kind:string)=>kinds.find(([id])=>id===kind)?.[1]||kind
const laneOf=(lane:string)=>lanes.find(([id])=>id===lane)?.[1]||lane
const active=(v:any)=>v?'停用':'启用'
const availability=(row:Row)=>row.Available?'可用':({supplier_disabled:'供应商停用',model_disabled:'模型停用',credential_missing:'未配置凭证',placeholder_model:'待填写模型',cooldown:'暂时冷却'} as Row)[row.UnavailableReason]||'不可用'
const affinity=ref(0),usageRefresh=ref(0),usageKey=ref(''),usageMember=ref('')
const quotaLabel=(v?:number)=>v?v.toLocaleString():'不限'
const keyRoutes=computed(()=>{
 const d=draft.value
 if(modalKind.value!=='keys'||!d.Policy?.Mode)return []
 return d.Features.flatMap((code:string)=>d.Aliases.map((alias:string)=>{
  const f=app.value.Features[code]
  const names=(f?.Effective?.[alias]||[]).map((id:string)=>data.value.models[id]).filter((m:Row)=>!f.Disabled&&m&&d.Policy.Lanes.includes(m.Lane))
  return {label:(f?.Name||code)+' · '+alias,count:names.length,available:names.filter((m:Row)=>m.Available).length}
 }))
})
const keyFilter=ref('')
const keyDialogTitle=computed(()=>(newCode.value?'创建':'管理')+' API Key')
const accessTypes:Record<string,string>={agent:'智能体接入',application:'应用接入'}
const accessLabels:Row={...accessTypes,business:'应用接入 · 用户 JWT',jwt:'应用接入 · 用户 JWT'}
const keyType=(row:Row)=>row.Policy?.Mode==='agent'?'agent':'application'
const canIssueJWT=(row:Row)=>row.Policy?.Mode==='business'||!!row.Policy?.AllowUserJWT
const keyList=computed(()=>entries(app.value.Keys).filter(row=>{
 return (!keyFilter.value||keyType(row)===keyFilter.value)
}))
function inspectUsage(id:string){usageKey.value=id;usageMember.value='';area.value='usage';usageRefresh.value++}
function memberUsage(id:string){modal.value=false;usageKey.value='';usageMember.value=id;area.value='usage';usageRefresh.value++}
function openGuide(row:Row){detail.value=row;modalKind.value='guide';modal.value=true}
function initialPolicy(){return {Mode:'agent',Owner:'',Expires:Math.floor(Date.now()/1000)+30*86400,Concurrency:2,DailyTokens:1000000,MonthlyCost:0,Lanes:['free','pass'],LogMode:'stats',LogDays:7}}
function changeRole(role:string){
 const policy=role==='agent'?initialPolicy():{Mode:'',AllowUserJWT:false}
 Object.assign(draft.value,{role,Native:false,Features:[],Aliases:[],Policy:policy,expiry:role==='agent'?new Date(Date.now()+30*86400000):null})
}
const appFeatures=computed(()=>entries(app.value.Features))
const appAliases=computed(()=> (app.value.Grants||[]).map((id:string)=>({id,...data.value.aliases[id]})))
const connections=computed(()=>connectionAlias.value?entries(data.value.aliases).filter(a=>a.id===connectionAlias.value):entries(data.value.aliases))
const routeConfigured=computed(()=>!!feature.value&&!!alias.value&&Object.prototype.hasOwnProperty.call(feature.value.Routes||{},aliasId.value))
const endpoint=computed(()=>({chat:'/v1/chat/completions',image:'/v1/images/generations',video:'/v1/videos/generations',speech:'/v1/audio/speech',transcriptions:'/v1/audio/transcriptions'} as Row)[alias.value?.Kind]||'')
const gatewayOrigin=window.location.origin
const recordPages=['requests','attempts','logs','tasks','activity','administrators','overview']
const api = createAdminApi(() => { person.value = null })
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
  area.value=platform.value?'overview':'usage';await refresh();await loadRows()
}
async function signIn(){await run(async()=>{person.value=await api('/login','POST',login.value);login.value.Password='';await enter()})}
async function logout(){await run(async()=>{await api('/logout','POST');person.value=null;data.value={revision:0,apps:{},suppliers:{},models:{},aliases:{}};appId.value='';rows.value=[];modal.value=false;token.value=''})}
async function changePassword(){await run(async()=>{await api('/password','POST',passwords.value);passwords.value={Current:'',Password:''};person.value=await api('/me');modal.value=false;await enter();ElMessage.success('密码已更新')})}
onMounted(async()=>{try{person.value=await api('/me');await enter()}catch{person.value=null}})
async function loadRows(){
  if(area.value==='routing'){await loadRecent();return}
  if(area.value==='usage'){usageRefresh.value++;return}
  if(!recordPages.includes(area.value))return
  rows.value=[]
  if(area.value==='administrators'||area.value==='overview'||area.value==='activity')rows.value=await api('/'+area.value)
  else if(appId.value)rows.value=await api('/apps/'+enc(appId.value)+'/records/'+area.value+'?q='+enc(query.value)+'&offset='+page.value*100)
}
async function loadRecent(){
 const app=appId.value,feature=featureId.value,alias=aliasId.value
 recent.value=[]
 if(!app||!feature||!alias)return
 const result=await api('/apps/'+enc(app)+'/records/requests?feature='+enc(feature)+'&alias='+enc(alias))
 if(appId.value===app&&featureId.value===feature&&aliasId.value===alias)recent.value=result.slice(0,10)
}
const enc=encodeURIComponent
function go(target:string){if(busy.value)return;usageKey.value='';usageMember.value='';area.value=target;page.value=0;query.value='';error.value='';rows.value=[];resetOrder();void run(loadRows)}
function switchApp(id:string,enter=false){usageKey.value='';usageMember.value='';if(enter)area.value='usage';appId.value=id;featureId.value=Object.keys(app.value.Features||{})[0]||'';aliasId.value=appAliases.value[0]?.id||'';page.value=0;query.value='';rows.value=[];resetOrder();void run(loadRows)}
function searchRecords(){page.value=0;void run(loadRows)}
function changePage(delta:number){if(busy.value||page.value+delta<0)return;page.value+=delta;void run(loadRows)}
function resetOrder(){affinity.value=feature.value?.Affinity?.[aliasId.value]||0;const current=feature.value?.Effective?.[aliasId.value]||[];order.value=[...current.filter((id:string)=>candidates.value.includes(id)),...candidates.value.filter(id=>!current.includes(id))];routeDirty.value=false}
watch([featureId,aliasId],()=>{resetOrder();if(area.value==='routing')void loadRecent().catch(()=>{recent.value=[]})})
function move(from:number,to:number){if(to<0||to>=order.value.length)return;const list=[...order.value];const id=list.splice(from,1)[0];if(id===undefined)return;list.splice(to,0,id);order.value=list;routeDirty.value=true}
function saveRoute(remove=false,clear=false){void run(async()=>{await save('/apps/'+enc(appId.value)+'/routes/'+enc(featureId.value),{Alias:aliasId.value,Order:order.value,Remove:remove,Affinity:affinity.value||0,Clear:clear});ElMessage.success(clear?'会话绑定已清除':'路由已生效')})}
function fromConnection(appCode:string,aliasCode:string){area.value='routing';switchApp(appCode);aliasId.value=aliasCode;featureId.value=appFeatures.value.find(f=>f.Routes?.[aliasCode]!==undefined&&!f.Disabled)?.id||featureId.value}
function exampleBody(){
 const model=aliasId.value,kind=alias.value?.Kind
 const candidate=currentOrder.value.map(id=>data.value.models[id]).find(m=>m?.Available)||data.value.models[currentOrder.value[0]]||{}
 if(kind==='image')return {model,prompt:'生成一张风景图',count:1,size:candidate.Sizes?.[0]||'1024x1024',output_format:'auto'}
 if(kind==='video')return {model,prompt:'生成短视频',duration_seconds:candidate.Durations?.[0]||5,resolution:candidate.Resolutions?.[0]||'720p',aspect_ratio:candidate.Aspects?.[0]||'16:9'}
 if(kind==='speech')return {model,input:'这是一段测试语音。',voice:candidate.VoiceAliases?.[0]||'default',response_format:'auto'}
 if(kind==='transcriptions')return {model,asset_id:'填写已上传的音频素材 ID'}
 return {model,messages:[{role:'user',content:'你好'}],stream:true,max_tokens:128}
}
function openInvocation(){invocation.value={key:'',auth:'application',useJWT:false,session:'',member:'',id:crypto.randomUUID?.()||'test-'+Date.now(),prompt:'',payload:JSON.stringify(exampleBody(),null,2),stream:true,maxTokens:128};invocationResult.value='';invocationText.value='';modalKind.value='invoke';modal.value=true}
async function readInvocationStream(response:Response){
 const reader=response.body?.getReader()
 if(!reader)throw Error('流式响应不可读')
 const decoder=new TextDecoder(),summary:Row={chunks:0}
 let buffer='',eventLines:string[]=[],done=false
 function consume(){
  if(!eventLines.length)return
  const data=eventLines.join('\n');eventLines=[]
  if(data==='[DONE]'){done=true;return}
  const item=JSON.parse(data)
  if(item.error)throw Error(item.error.message||item.error.code||'流式调用异常')
  for(const choice of item.choices||[]){
   if(typeof choice.delta?.content==='string'&&choice.delta.content){invocationText.value+=choice.delta.content;summary.chunks++}
   if(choice.finish_reason)summary.finish_reason=choice.finish_reason
  }
  if(item.model)summary.model=item.model
  if(item.usage)summary.usage=item.usage
  invocationResult.value=JSON.stringify(summary,null,2)
 }
 try{
  while(!done){
   const next=await reader.read()
   buffer+=decoder.decode(next.value,{stream:!next.done})
   let newline:number
   while(!done&&(newline=buffer.indexOf('\n'))>=0){
    const line=buffer.slice(0,newline).replace(/\r$/,'');buffer=buffer.slice(newline+1)
    if(!line)consume()
    else if(line.startsWith('data:'))eventLines.push(line.slice(5).replace(/^ /,''))
   }
   if(next.done){if(buffer.startsWith('data:'))eventLines.push(buffer.slice(5).replace(/^ /,''));consume();break}
  }
  if(!done)throw Error('流式响应未完整结束，请查看调用日志与用量详情')
  return summary
 }finally{await reader.cancel().catch(()=>{});reader.releaseLock()}
}
async function invoke(){await run(async()=>{
 const v=invocation.value
 if(!v.key.trim()||(v.auth!=='agent'&&!v.member.trim())||!v.id.trim())throw Error('请填写调用 Key、外部用户与请求号')
 let body:Row
 if(alias.value.Kind==='chat'){if(!v.prompt.trim())throw Error('请填写输入内容');if(!Number.isInteger(v.maxTokens)||v.maxTokens<1||v.maxTokens>2048)throw Error('请填写 1–2048 的最大输出 Token 数');body={model:aliasId.value,messages:[{role:'user',content:v.prompt}],stream:v.stream,max_tokens:v.maxTokens}}
 else {try{body=JSON.parse(v.payload)}catch{throw Error('请输入有效 JSON')}if(!body||typeof body!=='object'||Array.isArray(body))throw Error('请输入 JSON 对象');body.model=aliasId.value}
 invocationResult.value='';invocationText.value=''
 try{
  let bearer=v.key.trim()
  if(v.auth==='application'&&v.useJWT){
   const result=await fetch('/v1/token',{method:'POST',headers:{'Content-Type':'application/json',Authorization:'Bearer '+bearer,'X-MeterGate-Application':appId.value},body:JSON.stringify({user_id:v.member.trim(),feature:featureId.value})})
   const payload=await result.json()
   if(!result.ok)throw Error(errorLabels[payload.error]||'签发用户 JWT 失败')
   bearer=payload.access_token
  }
  const response=await fetch(endpoint.value,{method:'POST',headers:{'Content-Type':'application/json',Authorization:'Bearer '+bearer,'X-Session-ID':v.session.trim(),'X-MeterGate-Application':appId.value,'X-Feature-Code':featureId.value,...(v.auth==='application'&&!v.useJWT?{'X-External-User-Id':v.member.trim()}:{}),'Idempotency-Key':v.id.trim()},body:JSON.stringify(body)})
  const isStream=response.ok&&response.headers.get('Content-Type')?.includes('text/event-stream')
  const result=isStream?await readInvocationStream(response):await response.json().catch(()=>({error:'invalid_response'}))
  invocationResult.value=JSON.stringify(result,null,2)
  if(!response.ok)throw Error(errorLabels[result.error]||result.error||'调用失败')
  ElMessage.success(response.status===202?'任务已受理，可查询任务与用量':result.replay?'已返回原请求状态':'调用已完成，可查询用量和日志')
 }finally{v.key='';await refresh().then(loadRecent).catch(()=>{})}
})}
async function save(path:string,value:Row,method='PUT'){const result=await api(path,method,{Revision:data.value.revision,Value:value});await refresh();return result}
function modelDefaults():Row{return {Name:'',Supplier:Object.keys(data.value.suppliers)[0]||'',Model:'',Kind:'chat',Protocol:'openai-chat',Path:'/v1/chat/completions',Lane:'free',Cap:10000,Input:0,Output:0,CostUnit:'units',Disabled:false,Voices:{},QueryPath:'',ResourceID:'',Sizes:[],Resolutions:[],Aspects:[],Formats:[],Durations:[],MaxCount:1,ReferenceImages:false,AudioControl:false}}
function open(kind:string,row?:Row){
 modalKind.value=kind;newCode.value=!row
 const base:Record<string,Row>={apps:{Name:'',Daily:1000000,UserDaily:500000,Limit:4,UserLimit:2,Disabled:false,Grants:[],AssetHosts:[],NativeSuppliers:[]},suppliers:{Name:'',BaseURL:'https://',KeyEnv:'',Secret:'',ClearCredential:false,Disabled:false},models:modelDefaults(),aliases:{Name:'',Kind:'chat',Models:[],Disabled:false},features:{Name:'',Daily:app.value.Daily||100000,Limit:1,Lane:'free',Disabled:false},keys:{Name:'',Native:false,Disabled:false,Features:[],Aliases:[]},administrators:{Username:'',Role:'application',App:appId.value,Password:'',Disabled:false},reconcile:{Succeeded:true,Known:true,Input:0,Output:0,Cached:0,Evidence:''},cost:{Attempt:1,Cost:0,Evidence:''}}
 draft.value={id:'',...base[kind],...structuredClone(JSON.parse(JSON.stringify(row||{})))}
 for(const k of ['Grants','Models','Features','Aliases','Sizes','Resolutions','Aspects','Formats','Durations','AssetHosts','NativeSuppliers'])if(k in draft.value&&!draft.value[k])draft.value[k]=[]
 if(kind==='keys'){
   if(!row)changeRole(keyFilter.value||'application')
   else {
    draft.value.Policy??={Mode:''}
    draft.value.role=keyType(row)
    draft.value.showAdvanced=canIssueJWT(row)||row.Native
    draft.value.expiry=draft.value.Policy.Expires?new Date(draft.value.Policy.Expires*1000):null
   }
 }
 if(kind==='features')draft.value.FallbackLanes??=[]
 if(kind==='apps')draft.value.hostText=(draft.value.AssetHosts||[]).join(',')
 if(kind==='models'){for(const key of ['Sizes','Resolutions','Aspects','Formats','Durations'])draft.value[key+'Text']=(draft.value[key]||[]).join(',');draft.value.voiceText=Object.entries(draft.value.Voices||{}).map(([a,b])=>a+' = '+b).join('\n')}
 if(kind==='suppliers'){draft.value.Secret='';draft.value.ClearCredential=false}
 if(kind==='administrators'){draft.value.id=row?.Username||'';draft.value.Password=''}
 modal.value=true
}
function setKind(){draft.value.Protocol=protocols[draft.value.Kind]?.[0]?.[0]||'';setProtocol();draft.value.Models=[]}
function setProtocol(){draft.value.Path=({'openai-chat':'/v1/chat/completions','openai-responses':'/v1/responses',anthropic:'/v1/messages',gemini:'/v1beta/models/{model}:generateContent','openai-speech':'/v1/audio/speech','openai-transcriptions':'/v1/audio/transcriptions','volc-image':'/api/v3/images/generations','ali-image':'/api/v1/services/aigc/text2image/image-synthesis','openai-image':'/v1/images/generations','volc-video':'/api/v3/contents/generations/tasks','ali-video':'/api/v1/services/aigc/video-generation/video-synthesis','volc-speech':'/api/v3/tts/unidirectional','ali-speech':'/api/v1/services/aigc/multimodal-generation/generation'} as Row)[draft.value.Protocol]}
function split(value:any):string[]{return String(value||'').split(',').map(v=>v.trim()).filter(Boolean)}
function pick(keys:string[]){return Object.fromEntries(keys.map(k=>[k,draft.value[k]]))}
async function submit(){await run(async()=>{
 const d=draft.value,id=enc(d.id),base='/apps/'+enc(appId.value),kind=modalKind.value
 if(kind==='password'){return}
 if(kind==='apps')await save('/platform/apps/'+id,{...pick(['Name','Daily','UserDaily','Limit','UserLimit','Disabled','Grants']),AssetHosts:split(d.hostText),NativeSuppliers:d.NativeSuppliers||[]})
 if(kind==='suppliers')await save('/platform/suppliers/'+id,pick(['Name','BaseURL','KeyEnv','Secret','ClearCredential','Disabled']))
 if(kind==='models'){
  const voices=Object.fromEntries(String(d.voiceText||'').split('\n').filter(x=>x.trim()).map(line=>{const i=line.indexOf('=');if(i<1||!line.slice(i+1).trim())throw Error('音色格式为 别名 = 厂商音色');return [line.slice(0,i).trim(),line.slice(i+1).trim()]}))
  if(d.Kind!=='chat'&&d.CostUnit!=='tokens')d.Output=0
  await save('/platform/models/'+id,{...pick(['Name','Supplier','Model','Kind','Protocol','Path','Lane','Cap','Input','Output','CacheRead','CacheWrite','CacheHint','CostUnit','Disabled','QueryPath','ResourceID','MaxCount','ReferenceImages','AudioControl']),Voices:voices,Sizes:split(d.SizesText),Resolutions:split(d.ResolutionsText),Aspects:split(d.AspectsText),Formats:split(d.FormatsText),Durations:split(d.DurationsText).map(Number)})
 }
 if(kind==='aliases')await save('/platform/aliases/'+id,pick(['Name','Kind','Models','Disabled']))
 if(kind==='features')await save(base+'/features/'+id,pick(['Name','Daily','Limit','Lane','FallbackLanes','Disabled']))
 if(kind==='cost'){await api(base+'/attempts/'+id+'/cost','POST',pick(['Attempt','Cost','Evidence']));await loadRows()}
 if(kind==='reconcile'){await api(base+'/reconcile/'+id,'POST',pick(['Succeeded','Known','Input','Output','Cached','Evidence']));await loadRows()}
 if(kind==='keys'){
  const scope=d.Policy.Mode?{...d.Policy,Expires:d.expiry?Math.floor(d.expiry.getTime()/1000):0}:{AllowUserJWT:!!d.Policy.AllowUserJWT}
  if(d.Policy.Mode&&!d.Disabled){
   if(d.Policy.Mode==='agent'&&!d.Policy.Owner.trim())throw Error('请填写使用人 ID')
   if(!d.Features.length||!d.Aliases.length||!d.Policy.Lanes.length)throw Error(errorLabels.scope_required)
   if(!d.expiry||d.expiry.getTime()<=Date.now())throw Error('请选择未来的到期时间')
  }
  const result=await save(base+'/keys'+(newCode.value?'':'/'+id),{...pick(['Name','Disabled','Features','Aliases','Native']),...scope},newCode.value?'POST':'PUT')
  if(result.token){token.value=result.token;if(keyFilter.value)keyFilter.value=d.role}
 }
 if(kind==='administrators'){await api('/administrators/'+id,'PUT',pick(['Role','App','Password','Disabled']));await loadRows()}
 if(kind==='log-policy'){await save(base+'/log-policy',{Policy:d.Policy,Rules:d.Rules})}
 modal.value=false;ElMessage.success('已保存')
})}
async function copy(value:string){try{await navigator.clipboard.writeText(value);ElMessage.success('已复制')}catch{ElMessage.warning('请手动复制')}}
function editLogs(){draft.value={Policy:JSON.parse(JSON.stringify(app.value.LogPolicy||{Mode:'stats',Days:7})),Rules:JSON.parse(JSON.stringify(app.value.LogRules||[]))};modalKind.value='log-policy';modal.value=true}
function addRule(){draft.value.Rules.push({Feature:appFeatures.value[0]?.id||'',Alias:appAliases.value[0]?.id||'',Policy:{Mode:'stats',Days:7}})}
function showDetails(kind:string,id:string){void run(async()=>{detail.value=await api('/apps/'+enc(appId.value)+'/'+kind+'/'+enc(id));modalKind.value='task-detail';modal.value=true})}
function cancelTask(){void run(async()=>{await api('/apps/'+enc(appId.value)+'/tasks/'+enc(detail.value?.id)+'/cancel','POST',{});modal.value=false;await loadRows();ElMessage.success('取消请求已处理')})}
function showRequest(id:string){void run(async()=>{detail.value=await api('/apps/'+enc(appId.value)+'/requests/'+enc(id));modalKind.value='request-detail';modal.value=true})}
const logModes=[['off','关闭'],['stats','仅统计'],['content','统计与内容']]
const modelPages=[['connections','接入总览'],['suppliers','供应商与凭证'],['models','上游模型'],['aliases','模型别名']]
const recordColumns:Record<string,string>={session:'会话摘要',affinity:'复用路由',access_mode:'接入类型',first_ms:'首包耗时 ms',written:'缓存写入',app:'应用',members:'会员数',estimated_cost:'未核实估算（微美元）',unknown_cost:'成本未知次数',updated:'更新时间',requests:'请求数',review:'待核对',id:'请求号',member:'外部用户',feature:'功能',modality:'类型',state:'状态',supplier:'供应商',provider:'上游连接',model:'实际模型',protocol:'协议',lane:'通道',status:'HTTP',input:'输入计量',output:'输出计量',cost:'成本（微美元）',confirmed_cost:'核实成本（微美元）',attempt:'尝试序号',reserved:'预留（微美元）',created:'时间',actor:'操作人',action:'操作',target:'对象',revision:'配置版本',Username:'账号',Role:'身份',App:'所属应用',Disabled:'停用',MustChange:'待改密',log_mode:'记录方式',alias:'模型别名',cached:'缓存计量',provider_usage:'厂商报告用量',expires:'过期时间',key_id:'调用 Key 编号',}
const stateLabels:Row={succeeded:'成功',failed:'失败',running:'执行中',review:'待核对',cancelled:'已取消',submitting:'提交中',cancel_requested:'取消中'}
function display(key:string,value:any){if(value===null||value===undefined||value==='')return '—';if(key==='access_mode')return accessLabels[value]||value;if(key==='Role')return value==='platform'?'平台管理员':'应用管理员';if(typeof value==='object')return JSON.stringify(value);if(typeof value==='boolean')return value?'是':'否';if(['created','expires','updated'].includes(key))return new Date(value).toLocaleString();if(key==='lane')return laneOf(value);if(key==='state')return stateLabels[value]||value;if(key==='log_mode')return logModes.find(([id])=>id===value)?.[1]||value;if(key==='supplier')return nameOf(data.value.suppliers,value)===value?(entries(data.value.models).find(m=>m.Supplier===value)?.SupplierName||value):nameOf(data.value.suppliers,value);if(key==='modality')return kindOf(value);return value}
function unitLabel(modality:string,key:string){if(modality==='chat')return key==='input'?'输入 Token':key==='cached'?'缓存 Token':'输出 Token';return recordColumns[key]}
function unitValue(row:Row,key:string){const value=row[key];if(value===null||value===undefined)return '—';if(row.modality==='chat')return value+' Token';if(key==='input'){const unit=({image:'张',video:'秒',speech:'字符',transcriptions:'秒'} as Row)[row.modality];if(unit)return value+' '+unit}return display(key,value)}
const visibleRecordKeys=computed(()=>({requests:['id','member','feature','alias','supplier','model','input','cached','output','key_id','state','created'],logs:['id','member','feature','alias','supplier','model','input','cached','output','key_id','session','affinity','first_ms','log_mode','created','expires'],attempts:['id','member','attempt','supplier','model','status','input','output',...(platform.value?['cost','confirmed_cost','reserved']:[]),'created']} as Record<string,string[]>)[area.value]||Object.keys(rows.value[0]||{}))
function exportCSV(items:Row[],keys:string[],name:string){
 const cell=(value:any)=>{let s=String(value??'');if(typeof value==='string'&&/^[=+\-@\t\r]/.test(s))s="'"+s;return '"'+s.replaceAll('"','""')+'"'}
 const lines=[keys.map(key=>cell(recordColumns[key]||key)).join(','),...items.map(item=>keys.map(key=>cell(display(key,item[key]))).join(','))]
 const url=URL.createObjectURL(new Blob(['\uFEFF'+lines.join('\r\n')],{type:'text/csv;charset=utf-8'}));const link=document.createElement('a');link.href=url;link.download=name+'.csv';link.click();setTimeout(()=>URL.revokeObjectURL(url),1000)
}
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
      <template v-if="platform"><p>平台管理</p><button v-for="[id,name] in platformMenu.filter(([id])=>!['suppliers','models','aliases'].includes(id))" :key="id" :class="{selected:area===id||(id==='connections'&&modelPages.some(([page])=>page===area))}" @click="go(id)"><span class="nav-icon">▤</span>{{name}}</button></template>
      <p>应用工作区</p>
      <ElSelect v-if="platform" :model-value="appId" placeholder="选择应用" class="workspace" @change="switchApp"><ElOption v-for="a in entries(data.apps)" :key="a.id" :label="a.Name" :value="a.id"/></ElSelect>
      <div v-else class="workspace-name">{{app.Name||appId}}</div>
      <button v-for="[id,name] in appMenu" :key="id" :class="{selected:area===id}" :disabled="!appId" @click="go(id)"><span class="nav-icon">▤</span>{{name}}</button>
    </nav>
    <div class="account"><div class="avatar">{{platform?'平':'应'}}</div><div><b>{{person.Username}}</b><small>{{platform?'平台管理员':'应用管理员'}}</small><button class="link" @click="modalKind='password';modal=true">修改密码</button></div><button class="link exit" @click="logout">退出</button></div>
  </aside>
  <div class="main-wrap">
    <header><span>{{platformMenu.some(([id])=>id===area)?'平台管理':app.Name||'应用工作区'}}　/　<b>{{area==='usage'&&!platform?'会员用量':titles[area]}}</b></span><ElTag size="small" type="info">{{platform?'平台管理员':'应用管理员'}}</ElTag></header>
    <main>
      <div class="heading"><h1>{{area==='usage'&&!platform?'会员用量':titles[area]}}</h1><div class="actions">
        <ElButton @click="run(async()=>{await refresh();await loadRows()})" :loading="busy">刷新</ElButton>
        <ElButton v-if="['apps','suppliers','models','aliases','administrators','features','keys'].includes(area)" type="primary" @click="open(area)">＋ {{({apps:'新增应用',suppliers:'新增供应商',models:'新增模型',aliases:'新增别名',administrators:'新增管理员',features:'新增功能',keys:'创建 API Key'} as Row)[area]}}</ElButton>
        <ElButton v-if="area==='logs'" type="primary" @click="editLogs">日志设置</ElButton>
      </div></div>
      <ElAlert v-if="error" :title="error" type="error" :closable="false" class="alert"/>
      <div v-if="modelPages.some(([id])=>id===area)" class="model-tabs"><ElButton v-for="[id,name] in modelPages" :key="id" :type="area===id?'primary':'default'" @click="go(id)">{{id==='usage'&&!platform?'会员用量':name}}</ElButton></div>
      <template v-if="area==='connections'">
        <div class="filter"><ElSelect v-model="connectionAlias" clearable placeholder="全部模型别名"><ElOption v-for="a in entries(data.aliases)" :key="a.id" :label="a.id+' · '+a.Name" :value="a.id"/></ElSelect></div>
        <section v-for="a in connections" :key="a.id" class="panel"><div class="panel-head"><div><h2>{{a.id}} · {{a.Name}}</h2><small class="sub">{{kindOf(a.Kind)}} · {{active(a.Disabled)}}</small></div><ElButton @click="open('aliases',a)">绑定模型</ElButton></div>
          <ElTable :data="(a.Models||[]).map((id:string)=>({id,...data.models[id]}))" empty-text="尚未绑定上游模型"><ElTableColumn label="供应商" min-width="140"><template #default="{row}"><ElButton link type="primary" @click="open('suppliers',{id:row.Supplier,...data.suppliers[row.Supplier]})">{{row.SupplierName}}</ElButton></template></ElTableColumn><ElTableColumn label="实际模型" prop="Model" min-width="170"/><ElTableColumn label="协议" prop="Protocol" min-width="135"/><ElTableColumn label="通道"><template #default="{row}">{{laneOf(row.Lane)}}</template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}"><ElTag :type="row.Available?'success':'info'">{{availability(row)}}</ElTag></template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="open('models',row)">模型详情</ElButton></template></ElTableColumn></ElTable>
          <div class="panel-head connection-apps"><h2>已授权应用</h2><ElButton link type="primary" @click="go('apps')">应用授权</ElButton></div><ElTable :data="entries(data.apps).filter(x=>x.Grants?.includes(a.id))" empty-text="暂无应用授权"><ElTableColumn label="应用" prop="Name"/><ElTableColumn label="已启用功能"><template #default="{row}">{{entries(row.Features).filter(f=>f.Routes?.[a.id]!==undefined&&!f.Disabled).length}}</template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="fromConnection(row.id,a.id)">功能路由</ElButton></template></ElTableColumn></ElTable>
        </section><div v-if="!connections.length" class="panel empty">暂无模型别名</div>
      </template>
      <section v-else-if="area==='apps'" class="panel"><ElTable :data="entries(data.apps)">
        <ElTableColumn label="应用" min-width="180"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn>
        <ElTableColumn label="已授权别名"><template #default="{row}">{{row.Grants?.length||0}}</template></ElTableColumn><ElTableColumn label="并发限制" prop="Limit"/><ElTableColumn label="状态"><template #default="{row}"><ElTag :type="row.Disabled?'info':'success'">{{active(row.Disabled)}}</ElTag></template></ElTableColumn>
        <ElTableColumn label="操作" min-width="180"><template #default="{row}"><ElButton link type="primary" @click="switchApp(row.id,true)">进入应用</ElButton><ElButton link type="primary" @click="open('apps',row)">编辑 / 授权</ElButton></template></ElTableColumn>
      </ElTable></section>
      <section v-else-if="area==='suppliers'" class="panel"><ElTable :data="entries(data.suppliers)">
        <ElTableColumn label="供应商" min-width="150"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn><ElTableColumn label="Base URL" prop="BaseURL" min-width="240" show-overflow-tooltip/><ElTableColumn label="凭证"><template #default="{row}"><ElTag :type="row.HasCredential?'success':'warning'">{{row.HasCredential?'已配置':'未配置'}}</ElTag></template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}">{{active(row.Disabled)}}</template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="open('suppliers',row)">编辑凭证</ElButton></template></ElTableColumn>
      </ElTable></section>
      <section v-else-if="area==='models'" class="panel"><ElTable :data="entries(data.models)">
        <ElTableColumn label="模型" min-width="200"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.Model}}</small></template></ElTableColumn><ElTableColumn label="供应商" prop="SupplierName" min-width="150"/><ElTableColumn label="类型"><template #default="{row}">{{kindOf(row.Kind)}}</template></ElTableColumn><ElTableColumn label="协议" prop="Protocol" min-width="150"/><ElTableColumn label="通道"><template #default="{row}">{{laneOf(row.Lane)}}</template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}"><ElTag :type="row.Available?'success':'info'">{{availability(row)}}</ElTag></template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="open('models',row)">编辑</ElButton></template></ElTableColumn>
      </ElTable></section>
      <section v-else-if="area==='aliases'" class="panel"><ElTable :data="entries(data.aliases)">
        <ElTableColumn label="模型别名" min-width="170"><template #default="{row}"><b>{{row.id}}</b><small class="sub">{{row.Name}}</small></template></ElTableColumn><ElTableColumn label="类型"><template #default="{row}">{{kindOf(row.Kind)}}</template></ElTableColumn><ElTableColumn label="候选模型" min-width="280"><template #default="{row}"><div class="tags"><ElTag v-for="id in (row.Models||[])" :key="id" type="info">{{data.models[id]?.SupplierName}} / {{nameOf(data.models,id)}}</ElTag></div></template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}">{{active(row.Disabled)}}</template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="open('aliases',row)">绑定模型</ElButton></template></ElTableColumn>
      </ElTable></section>
      <section v-else-if="area==='features'" class="panel"><ElTable :data="appFeatures">
        <ElTableColumn label="功能" min-width="180"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn><ElTableColumn label="并发上限" prop="Limit"/><ElTableColumn v-if="platform" label="日预算（微美元）" prop="Daily"/><ElTableColumn label="通道"><template #default="{row}">{{laneOf(row.Lane)}}</template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}">{{active(row.Disabled)}}</template></ElTableColumn><ElTableColumn label="操作" min-width="160"><template #default="{row}"><ElButton link type="primary" @click="open('features',row)">编辑</ElButton><ElButton link type="primary" @click="featureId=row.id;go('routing')">功能路由</ElButton></template></ElTableColumn>
      </ElTable></section>
      <template v-else-if="area==='routing'">
        <section class="routing-picker"><div><label>业务功能</label><ElSelect v-model="featureId" placeholder="选择功能"><ElOption v-for="f in appFeatures" :key="f.id" :label="f.Name+' · '+f.id" :value="f.id"/></ElSelect></div><div><label>公开模型别名</label><ElSelect v-model="aliasId" placeholder="选择模型"><ElOption v-for="a in appAliases" :key="a.id" :label="a.Name+' · '+a.id" :value="a.id"/></ElSelect></div></section>
        <section class="panel" v-if="feature&&alias">
          <div v-if="alias.Kind==='chat'" class="filter affinity-filter"><ElSelect :model-value="affinity>0?'pin':'strict'" @change="(v:string)=>{affinity=v==='pin'?10:0;routeDirty=true}"><ElOption label="严格优先级" value="strict"/><ElOption label="会话亲和" value="pin"/></ElSelect>
 <template v-if="affinity"><ElInputNumber v-model="affinity" :min="1" :max="1440" @change="routeDirty=true"/> 分钟 <ElButton :disabled="routeDirty||!routeConfigured" @click="saveRoute(false,true)">清除会话绑定</ElButton></template></div>
 <div class="panel-head"><div><h2>上游调用顺序</h2><small class="sub">{{routeConfigured?'已启用':'未绑定'}} · {{laneOf(feature.Lane)}}</small></div><div class="actions"><ElButton @click="modalKind='contract';modal=true">调用参数</ElButton><ElButton v-if="endpoint" :disabled="!routeConfigured||routeDirty||feature.Disabled||alias.Disabled||app.Disabled||!currentOrder.some(id=>data.models[id]?.Available)" @click="openInvocation">测试调用</ElButton><ElButton v-if="routeConfigured" @click="saveRoute(true)" :disabled="busy">解除功能绑定</ElButton><ElButton type="primary" @click="saveRoute()" :disabled="busy||!currentOrder.length||(!routeDirty&&routeConfigured)">{{routeConfigured?'保存顺序':'启用调用'}}</ElButton></div></div>
          <ElTable :data="currentOrder.map(id=>({id,...data.models[id]}))"><ElTableColumn type="index" label="顺序" width="90"/><ElTableColumn label="供应商" prop="SupplierName" min-width="150"/><ElTableColumn label="实际模型" prop="Model" min-width="180"/><ElTableColumn label="通道" width="100"><template #default="{row}">{{laneOf(row.Lane)}}</template></ElTableColumn><ElTableColumn label="状态" width="105"><template #default="{row}"><ElTag :type="row.Available?'success':'info'">{{availability(row)}}</ElTag></template></ElTableColumn><ElTableColumn label="调整" width="210"><template #default="{$index}"><ElButton link type="primary" :disabled="$index===0" @click="move($index,0)">置顶</ElButton><ElButton link type="primary" :disabled="$index===0" @click="move($index,$index-1)">上移</ElButton><ElButton link type="primary" :disabled="$index===currentOrder.length-1" @click="move($index,$index+1)">下移</ElButton></template></ElTableColumn></ElTable>
        </section><div v-else class="panel empty">请选择已授权的别名与业务功能。</div>
        <section v-if="feature&&alias" class="panel"><div class="panel-head"><h2>最近调用</h2><ElButton @click="run(loadRecent)">刷新</ElButton></div><ElTable :data="recent" empty-text="暂无调用"><ElTableColumn label="时间" min-width="160"><template #default="{row}">{{display('created',row.created)}}</template></ElTableColumn><ElTableColumn label="请求号" prop="id" min-width="140" show-overflow-tooltip/><ElTableColumn label="命中供应商"><template #default="{row}">{{display('supplier',row.supplier)}}</template></ElTableColumn><ElTableColumn label="实际模型" prop="model" min-width="130"/><ElTableColumn label="会员 ID" prop="member"/><ElTableColumn label="状态"><template #default="{row}">{{display('state',row.state)}}</template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="showRequest(row.id)">详情</ElButton></template></ElTableColumn></ElTable></section>
      </template>
<template v-else-if="area==='keys'">
 <div v-if="area==='keys'" class="model-tabs">
  <ElButton :type="!keyFilter?'primary':'default'" @click="keyFilter=''">全部</ElButton>
  <ElButton v-for="(name,id) in accessTypes" :key="id" :type="keyFilter===id?'primary':'default'" @click="keyFilter=id">{{name}}</ElButton>
 </div>
 <section class="panel">
 <ElTable :key="area" :data="keyList" empty-text="暂无 API Key">
  <ElTableColumn label="API Key" min-width="195"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn>
  <ElTableColumn v-if="area==='keys'" label="接入方式" min-width="152"><template #default="{row}">
   {{accessTypes[keyType(row)]}}
   <small class="sub">{{row.Policy?.Owner|| (row.Policy?.Mode==='business'?'仅签发用户 JWT':canIssueJWT(row)?'直接调用 · 用户 JWT':'直接调用')}}</small>
  </template></ElTableColumn>
  <ElTableColumn v-if="area==='keys'" label="功能 / 别名" min-width="150"><template #default="{row}">{{row.Features?.join('、')||'全部功能'}}<small class="sub">{{row.Aliases?.join('、')||'全部授权'}}</small></template></ElTableColumn>
  <ElTableColumn v-if="area==='keys'" label="每日 Token / 并发" min-width="146"><template #default="{row}">{{row.Policy?.Mode?(quotaLabel(row.Policy.DailyTokens))+' / '+row.Policy.Concurrency:'—'}}</template></ElTableColumn>
  <ElTableColumn label="状态 / 到期" min-width="118"><template #default="{row}"><ElTag :type="row.Disabled?'info':row.Policy?.Expires&&row.Policy.Expires*1000<=Date.now()?'warning':'success'">{{row.Disabled?'停用':row.Policy?.Expires&&row.Policy.Expires*1000<=Date.now()?'已过期':'有效'}}</ElTag><small class="sub" v-if="row.Policy?.Expires">{{new Date(row.Policy.Expires*1000).toLocaleDateString()}}</small></template></ElTableColumn>
  <ElTableColumn label="操作" fixed="right" width="164"><template #default="{row}"><ElButton link type="primary" @click="open('keys',row)">{{row.Legacy?'停用':'管理'}}</ElButton><ElButton link type="primary" @click="openGuide(row)">接入</ElButton><ElButton link type="primary" @click="inspectUsage(row.id)">用量</ElButton></template></ElTableColumn>
 </ElTable></section></template>
      <UsageReport v-else-if="area==='usage'" :key="appId" :app-id="appId" :app="app" :platform="platform"
       :api="api" :refresh="usageRefresh" :initial-key="usageKey" :initial-member="usageMember" @request="showRequest" />
      <template v-else>
        <div v-if="['requests','attempts','logs','tasks'].includes(area)" class="filter"><ElInput v-model="query" placeholder="输入用户 ID / 请求号 / 功能" clearable @keyup.enter="searchRecords"/><ElButton @click="searchRecords">查询</ElButton></div>
        <div v-if="area==='overview'" class="stats"><div><small>应用总数</small><strong>{{Object.keys(data.apps).length}}</strong></div><div><small>今日调用</small><strong>{{rows.reduce((n,r)=>n+Number(r.requests||0),0)}}</strong></div><div><small>待核对</small><strong>{{rows.reduce((n,r)=>n+Number(r.review||0),0)}}</strong></div><div><small>今日成本（美元，不含预留）</small><strong>{{(rows.reduce((n,r)=>n+Number(r.cost||0),0)/1000000).toFixed(6)}}</strong></div></div>
        <section class="panel"><ElTable :data="rows" empty-text="暂无记录">
          <ElTableColumn v-for="key in visibleRecordKeys" :key="key" :label="recordColumns[key]||key" :min-width="['created','expires'].includes(key)?165:key==='id'?145:105" show-overflow-tooltip><template #default="{row}">{{['input','cached','output'].includes(key)?unitValue(row,key):display(key,row[key])}}</template></ElTableColumn>
          <ElTableColumn v-if="area==='administrators'||area==='logs'||area==='tasks'||['requests','attempts'].includes(area)" label="操作" min-width="90"><template #default="{row}"><ElButton v-if="area==='administrators'" link type="primary" :disabled="row.Username===person.Username" @click="open('administrators',row)">管理</ElButton><ElButton v-else-if="area==='logs'" link type="primary" @click="showRequest(row.id)">详情</ElButton><ElButton v-else-if="area==='tasks'" link type="primary" @click="showDetails('tasks',row.id)">详情</ElButton><template v-else-if="['attempts','requests'].includes(area)"><ElButton link type="primary" @click="showRequest(row.id)">详情</ElButton><ElButton v-if="platform&&area==='attempts'" link type="primary" :disabled="row.state==='running'" @click="open('cost',{id:row.id,Attempt:row.attempt,Cost:row.confirmed_cost??row.cost??0})">成本核对</ElButton><ElButton v-if="platform&&area==='requests'&&(row.state==='review'||(row.state==='succeeded'&&row.input==null))" link type="primary" @click="open('reconcile',row)">核对</ElButton></template></template></ElTableColumn>
        </ElTable><div v-if="['requests','attempts','logs','tasks'].includes(area)" class="pagination"><small>第 {{page+1}} 页 · {{rows.length}} 条记录</small><ElButton v-if="['requests','attempts','logs'].includes(area)" :disabled="!rows.length" @click="exportCSV(rows,visibleRecordKeys,area+'-'+appId+'-'+(page+1))">导出本页 CSV</ElButton><ElButton :disabled="page===0||busy" @click="changePage(-1)">上一页</ElButton><ElButton :disabled="rows.length<100||busy" @click="changePage(1)">下一页</ElButton></div></section>
      </template>
    </main>
  </div>
</div>
<ElDialog v-model="modal" :align-center="['keys','guide','invoke'].includes(modalKind)" :class="{'key-dialog':modalKind==='keys'}" :title="modalKind==='password'?'修改密码':modalKind==='guide'?'接入参数':modalKind==='contract'?'调用参数':modalKind==='invoke'?'测试调用':modalKind==='task-detail'?'媒体任务详情':modalKind==='cost'?'上游成本核对':modalKind==='reconcile'?'请求对账':modalKind==='log-policy'?'日志设置':modalKind==='request-detail'?'调用详情':modalKind==='keys'?keyDialogTitle:(newCode?'新增':'编辑')+(titles[modalKind]||'') " :width="modalKind==='request-detail'?'min(1050px, 94vw)':'min(680px, 94vw)'" destroy-on-close :show-close="!(modalKind==='invoke'&&busy)" :close-on-click-modal="!(modalKind==='invoke'&&busy)" :close-on-press-escape="!(modalKind==='invoke'&&busy)" @closed="invocation.key='';invocationResult='';invocationText=''">
  <ElForm v-if="modalKind==='password'" label-position="top" @submit.prevent="changePassword"><ElFormItem label="当前密码"><ElInput type="password" v-model="passwords.Current" show-password/></ElFormItem><ElFormItem label="新密码"><ElInput type="password" v-model="passwords.Password" show-password/></ElFormItem><ElButton type="primary" native-type="submit" :loading="busy">保存</ElButton></ElForm>
  <div v-else-if="modalKind==='guide'&&detail">
   <template v-if="keyType(detail)==='agent'">
    <h2>智能体接入</h2>
    <pre>Base URL   {{gatewayOrigin}}/v1
API Key    &lt;智能体 API Key&gt;
Model      {{detail.Aliases?.join(' / ')}}</pre>
   </template>
   <template v-else>
    <p class="key-note">应用 Key 仅保存在服务端。请先验证用户身份，再使用该用户的 ID。</p>
    <template v-if="detail.Policy?.Mode!=='business'">
     <h2>服务端直接调用</h2>
     <pre>Authorization: Bearer &lt;应用 Key&gt;
X-Feature-Code: {{detail.Features?.[0]||'功能编码'}}
X-External-User-Id: &lt;用户 ID&gt;
Idempotency-Key: &lt;唯一请求号&gt;</pre>
     <p class="key-note">在「功能路由」选择功能和模型，查看完整调用参数。</p>
    </template>
    <template v-if="canIssueJWT(detail)">
     <h2>签发用户 JWT</h2>
     <p class="key-note">服务端向网关申请最长 5 分钟的令牌，仅限指定用户和功能的文本调用。客户端只需拿到 access_token。</p>
     <pre>POST {{gatewayOrigin}}/v1/token
Authorization: Bearer &lt;应用 Key&gt;
Content-Type: application/json
{{JSON.stringify({user_id:"U1",feature:detail.Features?.[0]||'功能编码'})}}</pre>
    </template>
   </template>
   <pre v-if="keyType(detail)==='agent'||canIssueJWT(detail)">POST {{gatewayOrigin}}/v1/chat/completions
Authorization: Bearer &lt;{{keyType(detail)==='agent'?'智能体 API Key':'access_token'}}&gt;
Content-Type: application/json
Idempotency-Key: &lt;唯一请求号&gt;
{{JSON.stringify({model:detail.Aliases?.find((id:string)=>data.aliases[id]?.Kind==='chat')||'文本模型别名',messages:[{role:'user',content:'Hello'}],stream:true},null,2)}}</pre>
   <ElButton @click="copy(gatewayOrigin+'/v1')">复制 Base URL</ElButton>
  </div>
 <div v-else-if="modalKind==='contract'"><pre>POST {{gatewayOrigin}}{{endpoint}}
Authorization: Bearer &lt;应用 Key&gt;
X-Feature-Code: {{featureId}}
X-External-User-Id: &lt;外部用户 ID&gt;
Idempotency-Key: &lt;业务请求号&gt;
{{JSON.stringify(exampleBody(),null,2)}}</pre><template v-for="id in currentOrder" :key="id"><pre v-if="app.NativeSuppliers?.includes(data.models[id]?.Supplier)&& (data.models[id]?.NativePath||data.models[id]?.Path)">POST /native/{{data.models[id].Supplier}}{{data.models[id].NativePath||data.models[id].Path}}
X-Model-Alias: {{aliasId}}</pre></template><ElButton @click="modal=false">关闭</ElButton></div>
  <div v-else-if="modalKind==='task-detail'"><ElTable :data="Object.entries(detail||{}).filter(([k])=>!['result'].includes(k)).map(([k,v])=>({key:recordColumns[k]||k,value:String(v??'—')}))"><ElTableColumn label="字段" prop="key"/><ElTableColumn label="内容" prop="value"/></ElTable><pre v-if="detail?.result">{{JSON.stringify(detail.result,null,2)}}</pre><div class="dialog-actions"><ElButton v-if="modalKind==='task-detail'&&detail?.status==='running'" @click="cancelTask">取消任务</ElButton><ElButton @click="modal=false">关闭</ElButton></div></div>
  <ElForm v-else-if="modalKind==='invoke'" label-position="top" :disabled="busy" @submit.prevent="invoke">
    <ElAlert title="将通过当前应用路由发起实际模型请求，可能产生上游成本。" type="warning" :closable="false" class="alert"/>
    <div class="form-grid"><ElFormItem label="业务功能"><ElInput :model-value="featureId" readonly/></ElFormItem><ElFormItem label="模型别名"><ElInput :model-value="aliasId" readonly/></ElFormItem><ElFormItem v-if="alias?.Kind==='chat'" label="接入方式"><ElSelect v-model="invocation.auth" @change="invocation.useJWT=false"><ElOption v-for="(name,id) in accessTypes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
    <ElFormItem v-if="alias?.Kind==='chat'&&invocation.auth==='application'" label="使用用户 JWT"><ElSwitch v-model="invocation.useJWT"/></ElFormItem>
    <ElFormItem v-if="alias?.Kind==='chat'" label="会话 ID（可选）"><ElInput v-model="invocation.session"/></ElFormItem><ElFormItem :label="invocation.auth==='agent'?'智能体 API Key':'应用 Key'" class="wide"><ElInput v-model="invocation.key" type="password" autocomplete="off" show-password/></ElFormItem><ElFormItem v-if="invocation.auth!=='agent'" label="外部用户 ID"><ElInput v-model="invocation.member"/></ElFormItem><ElFormItem label="请求号（幂等）"><ElInput v-model="invocation.id"/></ElFormItem><ElFormItem v-if="alias?.Kind==='chat'" label="流式输出"><ElSwitch v-model="invocation.stream"/></ElFormItem><ElFormItem v-if="alias?.Kind==='chat'" label="最大输出 Token"><ElInputNumber v-model="invocation.maxTokens" :min="1" :max="2048" :step="32"/></ElFormItem><ElFormItem v-if="alias?.Kind==='chat'" label="输入内容" class="wide"><ElInput v-model="invocation.prompt" type="textarea" :rows="4"/></ElFormItem><ElFormItem v-else label="请求参数（JSON）" class="wide"><ElInput v-model="invocation.payload" type="textarea" :rows="8"/></ElFormItem></div>
    <div v-if="invocationText" class="stream-result"><h2>模型输出</h2><pre aria-live="polite">{{invocationText}}</pre></div><div v-if="invocationResult"><h2>调用结果</h2><pre>{{invocationResult}}</pre></div><div class="dialog-actions"><ElButton :disabled="busy" @click="modal=false">关闭</ElButton><ElButton type="primary" native-type="submit" :loading="busy">发送请求</ElButton></div>
  </ElForm>
  <div v-else-if="modalKind==='request-detail'&&detail?.request">
    <div class="panel-head"><div><h2>{{detail.request.id}}</h2><small class="sub">{{display('state',detail.request.state)}}</small></div><div class="actions"><ElButton v-if="['image','video','speech','transcriptions'].includes(detail.request.modality)" @click="showDetails('tasks',detail.request.id)">媒体任务</ElButton><ElButton @click="memberUsage(detail.request.member)">查看会员用量</ElButton></div></div>
    <div class="trace-grid"><div v-for="key in ['member','feature','alias','key_id','access_mode','session','affinity','first_ms','revision','created']" :key="key"><small>{{recordColumns[key]}}</small><b>{{display(key,detail.request[key])}}</b></div></div>
    <h2 class="detail-title">上游调用尝试</h2><ElTable :data="detail.attempts||[]"><ElTableColumn label="序号" prop="attempt" width="65"/><ElTableColumn label="供应商" min-width="110"><template #default="{row}">{{display('supplier',row.supplier)}}</template></ElTableColumn><ElTableColumn label="实际模型" prop="model" min-width="140"/><ElTableColumn label="协议" prop="protocol" min-width="130"/><ElTableColumn label="HTTP" prop="status" width="80"/><ElTableColumn v-for="key in ['input','cached','output']" :key="key" :label="unitLabel(detail.request.modality,key)" min-width="95"><template #default="{row}">{{unitValue({...row,modality:detail.request.modality},key)}}</template></ElTableColumn><ElTableColumn v-if="detail.request.modality==='chat'" label="缓存写入" prop="written" width="96"/><ElTableColumn v-if="platform" label="估算成本（微美元）" prop="cost" min-width="140"/><ElTableColumn v-if="platform" label="核实成本（微美元）" prop="confirmed_cost" min-width="140"/></ElTable>
    <template v-if="platform">
      <h2 class="detail-title">调用时的上游费率</h2>
      <small class="sub">单位为微美元 / 千单位。缓存列为空时按普通输入费率计算。</small>
      <ElTable :data="detail.attempts||[]">
        <ElTableColumn label="序号" prop="attempt" width="65"/>
        <ElTableColumn label="单位"><template #default="{row}">{{row.cost_unit==='tokens'||detail.request.modality==='chat'?'Token':({image:'张',speech:'字符',video:'秒',transcriptions:'秒'} as Row)[detail.request.modality]}}</template></ElTableColumn>
        <ElTableColumn label="输入" prop="input_rate"/><ElTableColumn label="输出" prop="output_rate"/>
        <ElTableColumn v-if="detail.request.modality==='chat'" label="缓存读取" prop="cache_read_rate"/>
        <ElTableColumn v-if="detail.request.modality==='chat'" label="缓存写入" prop="cache_write_rate"/>
        <ElTableColumn label="成本待核预留（微美元）" min-width="190"><template #default="{row}">{{row.cost==null&&row.confirmed_cost==null?row.reserved:'—'}}</template></ElTableColumn>
      </ElTable>
    </template>
    <h2 class="detail-title">调用日志</h2><p class="sub">{{detail.log?display('log_mode',detail.log.mode)+' · 保留至 '+display('expires',detail.log.expires):'日志未启用或已过期'}}</p><h3>请求内容</h3><pre>{{detail.log?.request||'未记录正文'}}</pre><h3>返回内容</h3><pre>{{detail.log?.response||'未记录正文'}}</pre>
  </div>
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
      <ElFormItem v-if="modalKind!=='keys'&&modalKind!=='reconcile'&&modalKind!=='cost'" :label="modalKind==='administrators'?'管理员账号':'编码'"><ElInput v-model="draft.id" :disabled="!newCode" placeholder="稳定英文编码"/></ElFormItem>
      <ElFormItem v-if="!['administrators','reconcile','cost'].includes(modalKind)" label="名称"><ElInput v-model="draft.Name" :disabled="draft.Legacy"/></ElFormItem>
      <template v-if="modalKind==='suppliers'"><ElFormItem class="wide" label="接入 Base URL"><ElInput v-model="draft.BaseURL" placeholder="https://ai-gateway.vercel.sh"/></ElFormItem><ElFormItem class="wide" label="上游 API Key（留空保留）"><ElInput v-model="draft.Secret" type="password" show-password autocomplete="new-password"/></ElFormItem><ElFormItem label="凭证环境变量（可选）"><ElInput v-model="draft.KeyEnv"/></ElFormItem><ElFormItem label="清除凭证"><ElSwitch v-model="draft.ClearCredential"/></ElFormItem></template>
      <template v-if="modalKind==='models'">
        <ElFormItem label="供应商"><ElSelect v-model="draft.Supplier"><ElOption v-for="s in entries(data.suppliers)" :key="s.id" :label="s.Name" :value="s.id"/></ElSelect></ElFormItem><ElFormItem label="实际模型标识"><ElInput v-model="draft.Model"/></ElFormItem>
        <ElFormItem label="模型类型"><ElSelect v-model="draft.Kind" :disabled="!newCode" @change="setKind"><ElOption v-for="[id,name] in kinds" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
        <ElFormItem label="标准协议"><ElSelect v-model="draft.Protocol" @change="setProtocol"><ElOption v-for="[id,name] in protocols[draft.Kind]||[]" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
        <ElFormItem class="wide" label="请求路径"><ElInput v-model="draft.Path"/></ElFormItem>
 <ElFormItem v-if="draft.Kind==='video'||draft.Protocol==='ali-image'" class="wide" label="查询路径（可选，包含 {task_id}）"><ElInput v-model="draft.QueryPath"/></ElFormItem>
 <ElFormItem v-if="draft.Protocol==='volc-speech'" label="语音 Resource ID"><ElInput v-model="draft.ResourceID"/></ElFormItem>
 <ElFormItem v-if="draft.Kind==='image'" label="图片尺寸（逗号分隔）"><ElInput v-model="draft.SizesText" placeholder="1024x1024,2048x2048"/></ElFormItem>
 <ElFormItem v-if="draft.Kind==='image'" label="最大张数"><ElInputNumber v-model="draft.MaxCount" :min="1" :max="8"/></ElFormItem>
 <ElFormItem v-if="draft.Kind==='video'" label="时长秒数（逗号分隔）"><ElInput v-model="draft.DurationsText" placeholder="5,10"/></ElFormItem>
 <ElFormItem v-if="draft.Kind==='video'" label="分辨率"><ElInput v-model="draft.ResolutionsText" placeholder="720p,1080p"/></ElFormItem>
 <ElFormItem v-if="draft.Kind==='video'" label="比例"><ElInput v-model="draft.AspectsText" placeholder="16:9,9:16"/></ElFormItem>
 <ElFormItem v-if="['image','speech'].includes(draft.Kind)" label="输出格式"><ElInput v-model="draft.FormatsText" placeholder="auto,mp3,wav"/></ElFormItem>
 <ElFormItem v-if="['image','video'].includes(draft.Kind)" label="支持参考图"><ElSwitch v-model="draft.ReferenceImages"/></ElFormItem>
 <ElFormItem v-if="draft.Kind==='video'" label="支持音频控制"><ElSwitch v-model="draft.AudioControl"/></ElFormItem><ElFormItem label="通道"><ElSelect v-model="draft.Lane" @change="draft.FallbackLanes=[]"><ElOption v-for="[id,name] in lanes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
        <template v-if="draft.Kind==='chat'"><ElFormItem label="缓存读取 / 千 Token（微美元）"><ElInputNumber v-model="draft.CacheRead" :min="0" placeholder="沿用输入费率"/></ElFormItem><ElFormItem label="缓存写入 / 千 Token（微美元）"><ElInputNumber v-model="draft.CacheWrite" :min="0" placeholder="沿用输入费率"/></ElFormItem><ElFormItem label="上游缓存提示"><ElSelect v-model="draft.CacheHint" placeholder="自动"><ElOption v-for="(label,id) in {auto:'自动',off:'不传提示',session:'X-Session-ID',prompt:'prompt_cache_key',ephemeral:'cache_control'}" :key="id" :label="label" :value="id==='auto'?'':id"/></ElSelect></ElFormItem></template>
 <ElFormItem label="上游成本计量"><ElSelect v-model="draft.CostUnit"><ElOption label="实际用量（Token、张、秒或字符）" value="units"/><ElOption label="厂商 Token" value="tokens"/></ElSelect></ElFormItem><ElFormItem label="单次成本预留（微美元）"><ElInputNumber v-model="draft.Cap" :min="1"/></ElFormItem><ElFormItem :label="draft.Kind==='chat'||draft.CostUnit==='tokens'?'输入费率 / 千 Token（微美元）':'每千'+({image:'张',video:'秒',speech:'字符',transcriptions:'秒'} as Row)[draft.Kind]+'（微美元）'"><ElInputNumber v-model="draft.Input" :min="0"/></ElFormItem><ElFormItem v-if="draft.Kind==='chat'||draft.CostUnit==='tokens'" label="输出费率 / 千 Token（微美元）"><ElInputNumber v-model="draft.Output" :min="0"/></ElFormItem><ElFormItem v-if="draft.Kind==='speech'" class="wide" label="通用音色映射（每行 别名 = 厂商音色）"><ElInput v-model="draft.voiceText" type="textarea" :rows="4"/></ElFormItem>
      </template>
      <template v-if="modalKind==='aliases'"><ElFormItem label="模型类型"><ElSelect v-model="draft.Kind" :disabled="!newCode" @change="draft.Models=[]"><ElOption v-for="[id,name] in kinds" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem><ElFormItem class="wide" label="绑定上游模型"><ElCheckboxGroup v-model="draft.Models" class="choices"><ElCheckbox v-for="m in entries(data.models).filter(x=>x.Kind===draft.Kind)" :key="m.id" :value="m.id">{{m.SupplierName}} / {{m.Model}} · {{laneOf(m.Lane)}}</ElCheckbox></ElCheckboxGroup></ElFormItem></template>
      <template v-if="modalKind==='apps'"><ElFormItem label="应用并发"><ElInputNumber v-model="draft.Limit" :min="1"/></ElFormItem><ElFormItem label="用户并发"><ElInputNumber v-model="draft.UserLimit" :min="1"/></ElFormItem><ElFormItem label="应用日预算（微美元）"><ElInputNumber v-model="draft.Daily" :min="1"/></ElFormItem><ElFormItem label="用户日预算（微美元）"><ElInputNumber v-model="draft.UserDaily" :min="1"/></ElFormItem><ElFormItem class="wide" label="受控素材域名（逗号分隔）"><ElInput v-model="draft.hostText" placeholder="assets.example.com"/></ElFormItem><ElFormItem class="wide" label="原生代理供应商授权"><ElCheckboxGroup v-model="draft.NativeSuppliers" class="choices"><ElCheckbox v-for="s in entries(data.suppliers)" :key="s.id" :value="s.id">{{s.Name}}</ElCheckbox></ElCheckboxGroup></ElFormItem><ElFormItem class="wide" label="模型别名授权"><ElCheckboxGroup v-model="draft.Grants" class="choices"><ElCheckbox v-for="a in entries(data.aliases)" :key="a.id" :value="a.id">{{a.id}} · {{a.Name}}</ElCheckbox></ElCheckboxGroup></ElFormItem></template>
 <template v-if="modalKind==='features'"><ElFormItem label="功能并发"><ElInputNumber v-model="draft.Limit" :min="1"/></ElFormItem><ElFormItem v-if="platform" label="通道"><ElSelect v-model="draft.Lane" @change="draft.FallbackLanes=[]"><ElOption v-for="[id,name] in lanes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem><ElFormItem v-if="platform" class="wide" label="额外通道（须同时授权令牌）"><ElCheckboxGroup v-model="draft.FallbackLanes"><ElCheckbox v-for="[id,label] in lanes.filter(([x])=>x!==draft.Lane)" :key="id" :value="id">{{label}}</ElCheckbox></ElCheckboxGroup></ElFormItem><ElFormItem v-if="platform" label="功能日预算（微美元）"><ElInputNumber v-model="draft.Daily" :min="1"/></ElFormItem></template>
<template v-if="modalKind==='keys'&&!draft.Legacy">
 <ElFormItem label="接入方式"><ElSelect v-model="draft.role" :disabled="!newCode" @change="changeRole"><ElOption v-for="(name,id) in accessTypes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
 <p v-if="draft.Policy.Mode==='business'" class="wide key-note">此应用 Key 仅可签发用户 JWT。需要服务端直调时，请创建新的应用 Key。</p>
 <p v-else class="wide key-note">{{draft.role==='agent'?'适合智能体客户端，绑定一个用户和一个功能。':'适合业务后端，用应用 Key 直接调用，按请求指定用户和功能。'}}</p>
 <template v-if="draft.Policy.Mode">
 <ElFormItem v-if="draft.role==='agent'" label="使用人 ID"><ElInput v-model="draft.Policy.Owner" placeholder="绑定外部会员 ID"/></ElFormItem>
 <ElFormItem label="到期时间"><ElDatePicker type="datetime" v-model="draft.expiry" :clearable="false"/></ElFormItem>
 <ElFormItem label="每日 Token（0 不限）"><ElInputNumber :min="0" v-model="draft.Policy.DailyTokens"/></ElFormItem>
 <ElFormItem label="最大并发"><ElInputNumber :min="1" :max="10000" v-model="draft.Policy.Concurrency"/></ElFormItem>
 <ElFormItem v-if="platform" label="月预算（微美元，0 不限）"><ElInputNumber :min="0" v-model="draft.Policy.MonthlyCost"/></ElFormItem>
 <ElFormItem class="wide" label="授权通道"><ElCheckboxGroup v-model="draft.Policy.Lanes"><ElCheckbox v-for="[id,label] in lanes" :key="id" :value="id">{{label}}</ElCheckbox></ElCheckboxGroup></ElFormItem>
 <ElFormItem label="调用日志"><ElSelect v-model="draft.Policy.LogMode"><ElOption label="跟随应用" value=""/><ElOption v-for="[id,name] in logModes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
 <ElFormItem v-if="draft.Policy.LogMode" label="保留天数"><ElInputNumber :min="1" :max="365" v-model="draft.Policy.LogDays"/></ElFormItem>
 </template>
 <div v-if="keyRoutes.length" class="wide"><div v-for="r in keyRoutes" :key="r.label" class="key-route"><span>{{r.label}}</span><ElTag :type="r.available?'success':'warning'">{{r.count?r.available+' / '+r.count+' 可用':'通道或路由不匹配'}}</ElTag></div></div>
 <ElFormItem v-if="draft.role==='agent'" label="绑定功能"><ElSelect placeholder="选择功能" :model-value="draft.Features[0]" @change="(v:string)=>draft.Features=[v]"><ElOption v-for="f in appFeatures" :key="f.id" :value="f.id" :label="f.Name"/></ElSelect></ElFormItem>
 <ElFormItem v-else class="wide" :label="draft.Policy.Mode?'授权功能':'功能范围（未选表示全部）'"><ElCheckboxGroup v-model="draft.Features"><ElCheckbox v-for="f in appFeatures" :key="f.id" :value="f.id">{{f.Name}}</ElCheckbox></ElCheckboxGroup></ElFormItem>
 <ElFormItem class="wide" :label="draft.Policy.Mode?'授权模型别名':'别名范围（未选表示全部授权）'"><ElCheckboxGroup v-model="draft.Aliases"><ElCheckbox v-for="a in appAliases.filter((a:Row)=>!draft.Policy.Mode||a.Kind==='chat')" :key="a.id" :value="a.id">{{a.id}}</ElCheckbox></ElCheckboxGroup></ElFormItem>
 <details v-if="draft.role==='application'&&!draft.Policy.Mode" class="wide advanced-key" :open="draft.showAdvanced">
  <summary>高级设置</summary>
  <ElFormItem label="允许签发用户 JWT"><ElSwitch v-model="draft.Policy.AllowUserJWT"/></ElFormItem>
  <p class="key-note">服务端验证用户后，用同一把应用 Key 调用 /v1/token，获取绑定用户和功能的短期令牌。仅支持文本调用，最长有效期 5 分钟。</p>
  <ElFormItem label="允许原生媒体代理"><ElSwitch v-model="draft.Native"/></ElFormItem>
 </details>
 </template>
      <template v-if="modalKind==='administrators'"><ElFormItem label="身份"><ElSelect v-model="draft.Role"><ElOption label="平台管理员" value="platform"/><ElOption label="应用管理员" value="application"/></ElSelect></ElFormItem><ElFormItem v-if="draft.Role==='application'" label="所属应用"><ElSelect v-model="draft.App"><ElOption v-for="a in entries(data.apps)" :key="a.id" :label="a.Name" :value="a.id"/></ElSelect></ElFormItem><ElFormItem class="wide" label="初始 / 重置密码（留空保持原密码）"><ElInput v-model="draft.Password" type="password" show-password/></ElFormItem></template>
 <template v-if="modalKind==='cost'"><ElFormItem label="尝试编号"><ElInputNumber v-model="draft.Attempt" :min="1" disabled/></ElFormItem><ElFormItem label="已核实成本（微美元）"><ElInputNumber v-model="draft.Cost" :min="0"/></ElFormItem><ElFormItem class="wide" label="账单或对账依据"><ElInput v-model="draft.Evidence" type="textarea"/></ElFormItem></template><template v-if="modalKind==='reconcile'"><ElFormItem label="模型执行成功"><ElSwitch v-model="draft.Succeeded"/></ElFormItem><ElFormItem label="上游用量已确认"><ElSwitch v-model="draft.Known"/></ElFormItem><ElFormItem label="输入用量"><ElInputNumber v-model="draft.Input" :min="0"/></ElFormItem><ElFormItem label="输出用量"><ElInputNumber v-model="draft.Output" :min="0"/></ElFormItem><ElFormItem label="缓存输入 Token"><ElInputNumber v-model="draft.Cached" :min="0"/></ElFormItem><ElFormItem class="wide" label="核对依据"><ElInput v-model="draft.Evidence" type="textarea"/></ElFormItem></template>
 <ElFormItem v-if="!['reconcile','cost'].includes(modalKind)&&(modalKind!=='keys'||!newCode)" label="停用"><ElSwitch v-model="draft.Disabled"/></ElFormItem>
    </div>
    <div class="dialog-actions"><ElButton @click="modal=false">取消</ElButton><ElButton type="primary" native-type="submit" :loading="busy">{{modalKind==='keys'&&newCode?'创建':'保存'}}</ElButton></div>
  </ElForm>
</ElDialog>
<ElDialog :model-value="!!token" title="新凭证" width="min(600px, 94vw)" :show-close="false"><p>请保存此密钥，关闭后无法再次查看。</p><ElInput :model-value="token" readonly/><div class="dialog-actions"><ElButton @click="copy(token)">复制</ElButton><ElButton type="primary" @click="token=''">已保存</ElButton></div></ElDialog>
</template>
<style src="./styles/console.css"></style>
