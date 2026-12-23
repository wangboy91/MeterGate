<script setup lang="ts">
import { computed, ref, watch, onMounted } from 'vue'
import { ElAlert, ElButton, ElCheckbox, ElCheckboxGroup, ElDialog, ElForm, ElFormItem, ElInput, ElInputNumber, ElSelect, ElOption, ElSwitch, ElTable, ElTableColumn, ElTag, ElMessage } from 'element-plus'
type Row=Record<string,any>
type Admin={Username:string,Role:string,App:string,MustChange:boolean}
const person=ref<Admin|null>(null), login=ref({Username:'admin',Password:''}), passwords=ref({Current:'',Password:''})
const data=ref<Row>({revision:0,apps:{},suppliers:{},models:{},aliases:{}})
const area=ref('apps'), appId=ref(''), error=ref(''), busy=ref(false), rows=ref<Row[]>([]), query=ref('')
const page=ref(0)
const modal=ref(false), modalKind=ref(''), draft=ref<Row>({}), newCode=ref(false), token=ref(''), detail=ref<Row|null>(null)
const featureId=ref(''), aliasId=ref(''), order=ref<string[]>([]), routeDirty=ref(false), wallet=ref<Row|null>(null), walletMember=ref('')
const recent=ref<Row[]>([]), connectionAlias=ref('')
const invocation=ref({key:'',member:'',id:'',prompt:'',order:'',payload:'',stream:true,maxTokens:128}), invocationResult=ref(''), invocationText=ref('')
const quoteFeature=ref<Row|null>(null), quoteInput=ref({Kind:'chat',Spec:'',Input:1000,Output:1000,Cached:0}), quoteResult=ref<Row|null>(null)
const platform=computed(()=>person.value?.Role==='platform')
const app=computed(()=>data.value.apps[appId.value]||{})
const feature=computed(()=>app.value.Features?.[featureId.value])
const alias=computed(()=>data.value.aliases[aliasId.value])
const candidates=computed<string[]>(()=>alias.value?.Models?.filter((id:string)=>data.value.models[id]?.Lane===feature.value?.Lane)||[])
const pointTypes=computed(()=>entries(app.value.PointTypes||{general:{Name:'通用积分'}}))
const walletCurrency=ref('general')
const debitModes=[['pre','预扣'],['post','后扣'],['meter','仅计量']]
const rateMetrics=[['input_token','普通输入 Token / 千'],['cached_token','缓存 Token / 千'],['output_token','输出 Token / 千'],['image','图片 / 张'],['video_second','视频 / 秒'],['speech_character','语音字符 / 千'],['audio_second','转写 / 秒'],['call','调用 / 次'],['business_event','业务项目 / 次']]
const unitScale=(metric:string)=>['input_token','cached_token','output_token','speech_character'].includes(metric)?1:1000
const currentOrder=computed<string[]>(()=>order.value.filter(id=>candidates.value.includes(id)))
const entries=(map:Row|undefined)=>Object.entries(map||{}).map(([id,value])=>({id,...value}))
const platformMenu=[['overview','运行概览'],['apps','应用管理'],['connections','模型管理'],['suppliers','供应商'],['models','上游模型'],['aliases','模型别名'],['administrators','后台管理员'],['activity','授权记录']]
const appMenu=[['features','应用与功能'],['keys','应用接入'],['routing','功能路由'],['billing','计费管理'],['orders','订单中心'],['members','积分中心'],['types','积分类型'],['requests','用量明细'],['attempts','调用尝试'],['logs','调用日志'],['tasks','多媒体任务']]
const titles=Object.fromEntries([...platformMenu,...appMenu])
const kinds=[['chat','文本对话'],['speech','语音合成'],['transcriptions','语音转写'],['image','图片生成'],['video','视频生成']]
const protocols:Record<string, string[][]>={chat:[['openai-chat','OpenAI Chat Completions'],['openai-responses','OpenAI Responses'],['anthropic','Anthropic Messages'],['gemini','Gemini generateContent']],speech:[['openai-speech','OpenAI 兼容语音合成'],['volc-speech','火山语音 HTTP Chunked'],['ali-speech','阿里 Qwen TTS']],transcriptions:[['openai-transcriptions','OpenAI 兼容音频转写']],image:[['volc-image','火山 Seedream'],['ali-image','阿里 Wan 异步生图'],['openai-image','OpenAI 兼容生图']],video:[['volc-video','火山 Seedance'],['ali-video','阿里 Wan 视频']]}
const lanes=[['free','免费'],['pass','订阅 / Token Pass'],['paid','付费']]
const nameOf=(map:Row,id:string)=>map?.[id]?.Name||id
const kindOf=(kind:string)=>kinds.find(([id])=>id===kind)?.[1]||kind
const laneOf=(lane:string)=>lanes.find(([id])=>id===lane)?.[1]||lane
const active=(v:any)=>v?'停用':'启用'
const availability=(row:Row)=>row.Available?'可用':({supplier_disabled:'供应商停用',model_disabled:'模型停用',credential_missing:'未配置凭证',placeholder_model:'待填写模型',cooldown:'暂时冷却'} as Row)[row.UnavailableReason]||'不可用'
const keyList=computed(()=>entries(app.value.Keys))
const appFeatures=computed(()=>entries(app.value.Features))
const appAliases=computed(()=> (app.value.Grants||[]).map((id:string)=>({id,...data.value.aliases[id]})))
const connections=computed(()=>connectionAlias.value?entries(data.value.aliases).filter(a=>a.id===connectionAlias.value):entries(data.value.aliases))
const routeConfigured=computed(()=>!!feature.value&&!!alias.value&&Object.prototype.hasOwnProperty.call(feature.value.Routes||{},aliasId.value))
const endpoint=computed(()=>({chat:'/v1/chat/completions',image:'/v1/images/generations',video:'/v1/videos/generations',speech:'/v1/audio/speech',transcriptions:'/v1/audio/transcriptions'} as Row)[alias.value?.Kind]||'')
const gatewayOrigin=window.location.origin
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
  if(area.value==='routing'){await loadRecent();return}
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
function go(target:string){if(busy.value)return;area.value=target;page.value=0;query.value='';wallet.value=null;error.value='';rows.value=[];resetOrder();void run(loadRows)}
function switchApp(id:string,enter=false){walletCurrency.value='general';if(enter)area.value='features';appId.value=id;featureId.value=Object.keys(app.value.Features||{})[0]||'';aliasId.value=appAliases.value[0]?.id||'';page.value=0;query.value='';wallet.value=null;rows.value=[];resetOrder();void run(loadRows)}
function searchRecords(){page.value=0;wallet.value=null;void run(loadRows)}
function changePage(delta:number){if(busy.value||page.value+delta<0)return;page.value+=delta;void run(loadRows)}
function resetOrder(){const current=feature.value?.Effective?.[aliasId.value]||[];order.value=[...current.filter((id:string)=>candidates.value.includes(id)),...candidates.value.filter(id=>!current.includes(id))];routeDirty.value=false}
watch([featureId,aliasId],()=>{resetOrder();if(area.value==='routing')void loadRecent().catch(()=>{recent.value=[]})})
function move(from:number,to:number){if(to<0||to>=order.value.length)return;const list=[...order.value];const id=list.splice(from,1)[0];if(id===undefined)return;list.splice(to,0,id);order.value=list;routeDirty.value=true}
function saveRoute(remove=false){void run(async()=>{await save('/apps/'+enc(appId.value)+'/routes/'+enc(featureId.value),{Alias:aliasId.value,Order:order.value,Remove:remove});ElMessage.success('调用顺序已生效')})}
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
function openInvocation(){invocation.value={key:'',member:'',id:crypto.randomUUID?.()||'test-'+Date.now(),prompt:'',order:'',payload:JSON.stringify(exampleBody(),null,2),stream:true,maxTokens:128};invocationResult.value='';invocationText.value='';modalKind.value='invoke';modal.value=true}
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
  if(item.metergate)summary.metergate=item.metergate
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
  if(!done)throw Error('流式响应未完整结束，请查看调用日志和账务状态')
  return summary
 }finally{await reader.cancel().catch(()=>{});reader.releaseLock()}
}
async function invoke(){await run(async()=>{
 const v=invocation.value
 if(!v.key.trim()||!v.member.trim()||!v.id.trim())throw Error('请填写调用 Key、外部用户与请求号')
 let body:Row
 if(alias.value.Kind==='chat'){if(!v.prompt.trim())throw Error('请填写输入内容');if(!Number.isInteger(v.maxTokens)||v.maxTokens<1||v.maxTokens>2048)throw Error('请填写 1–2048 的最大输出 Token 数');body={model:aliasId.value,messages:[{role:'user',content:v.prompt}],stream:v.stream,max_tokens:v.maxTokens}}
 else {try{body=JSON.parse(v.payload)}catch{throw Error('请输入有效 JSON')}if(!body||typeof body!=='object'||Array.isArray(body))throw Error('请输入 JSON 对象');body.model=aliasId.value}
 if(feature.value?.Order){if(!v.order.trim())throw Error('组合订单功能需要已有订单编号');body.order_id=v.order.trim()}
 invocationResult.value='';invocationText.value=''
 try{
  const response=await fetch(endpoint.value,{method:'POST',headers:{'Content-Type':'application/json',Authorization:'Bearer '+v.key.trim(),'X-MeterGate-Application':appId.value,'X-Feature-Code':featureId.value,'X-External-User-Id':v.member.trim(),'Idempotency-Key':v.id.trim()},body:JSON.stringify(body)})
  const isStream=response.ok&&response.headers.get('Content-Type')?.includes('text/event-stream')
  const result=isStream?await readInvocationStream(response):await response.json().catch(()=>({error:'invalid_response'}))
  invocationResult.value=JSON.stringify(result,null,2)
  if(!response.ok)throw Error(errorLabels[result.error]||result.error||'调用失败')
  if(result.metergate?.state==='review')ElMessage.warning('调用结束，积分结算待核对')
  else ElMessage.success(response.status===202?'任务已受理，可查询任务与计费':result.replay?'已返回原请求状态':'调用已完成，可查询计费和日志')
 }finally{v.key='';await refresh().then(loadRecent).catch(()=>{})}
})}
function openQuote(row:Row){quoteFeature.value=row;quoteInput.value={Kind:'chat',Spec:'',Input:1000,Output:1000,Cached:0};quoteResult.value=null;modalKind.value='quote';modal.value=true}
function resetQuoteKind(){quoteInput.value.Input=quoteInput.value.Kind==='chat'?1000:1;quoteInput.value.Output=quoteInput.value.Kind==='chat'?1000:0;quoteInput.value.Cached=0;quoteInput.value.Spec='';quoteResult.value=null}
async function calculateQuote(){await run(async()=>{quoteResult.value=await api('/apps/'+enc(appId.value)+'/features/'+enc(quoteFeature.value!.id)+'/quote','POST',quoteInput.value)})}
async function save(path:string,value:Row,method='PUT'){const result=await api(path,method,{Revision:data.value.revision,Value:value});await refresh();return result}
function modelDefaults():Row{return {Name:'',Supplier:Object.keys(data.value.suppliers)[0]||'',Model:'',Kind:'chat',Protocol:'openai-chat',Path:'/v1/chat/completions',Lane:'free',Cap:10000,Input:0,Output:0,CostUnit:'units',Disabled:false,Voices:{},QueryPath:'',ResourceID:'',Sizes:[],Resolutions:[],Aspects:[],Formats:[],Durations:[],MaxCount:1,ReferenceImages:false,AudioControl:false}}
function open(kind:string,row?:Row){
 modalKind.value=kind;newCode.value=!row
 const base:Record<string,Row>={apps:{Name:'',Daily:1000000,UserDaily:500000,Limit:4,UserLimit:2,Disabled:false,Grants:[],AssetHosts:[],NativeSuppliers:[]},suppliers:{Name:'',BaseURL:'https://',KeyEnv:'',Secret:'',ClearCredential:false,Disabled:false},models:modelDefaults(),aliases:{Name:'',Kind:'chat',Models:[],Disabled:false},features:{Name:'',Price:0,PerK:0,Daily:app.value.Daily||100000,Limit:1,Lane:'free',Order:false,Disabled:false,Required:[],Currency:'general',DebitMode:'pre',Rates:[]},types:{Name:'',CreditLimit:0,Disabled:false},keys:{Name:'',Finance:false,Native:false,Disabled:false,Features:[],Aliases:[]},administrators:{Username:'',Role:'application',App:appId.value,Password:'',Disabled:false},wallet:{member:query.value,action:'grants',Amount:100,Reference:'',ExpiresAt:'',Currency:walletCurrency.value,id:''},reconcile:{Delivered:true,Known:true,Input:0,Output:0,Cached:0,Spec:'',Evidence:''},cost:{Attempt:1,Cost:0,Evidence:''},order:{Member:'',Feature:appFeatures.value.find(f=>f.Order)?.id||'',OrderID:'',ID:'',Action:'start',Amount:undefined,Delivered:true}}
 draft.value={id:'',...base[kind],...structuredClone(JSON.parse(JSON.stringify(row||{})))}
 for(const k of ['Grants','Models','Required','Features','Aliases','Rates','Sizes','Resolutions','Aspects','Formats','Durations','AssetHosts','NativeSuppliers'])if(k in draft.value&&!draft.value[k])draft.value[k]=[]
 if(kind==='apps')draft.value.hostText=(draft.value.AssetHosts||[]).join(',')
 if(kind==='features'){draft.value.Currency=draft.value.Currency||'general';draft.value.DebitMode=draft.value.DebitMode||'pre';draft.value.rateRows=(draft.value.Rates||[]).map((r:Row)=>({...r,Points:r.Milli/unitScale(r.Metric)}))}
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
  await save('/platform/models/'+id,{...pick(['Name','Supplier','Model','Kind','Protocol','Path','Lane','Cap','Input','Output','CostUnit','Disabled','QueryPath','ResourceID','MaxCount','ReferenceImages','AudioControl']),Voices:voices,Sizes:split(d.SizesText),Resolutions:split(d.ResolutionsText),Aspects:split(d.AspectsText),Formats:split(d.FormatsText),Durations:split(d.DurationsText).map(Number)})
 }
 if(kind==='aliases')await save('/platform/aliases/'+id,pick(['Name','Kind','Models','Disabled']))
 if(kind==='features')await save(base+'/features/'+id,{...pick(['Name','Price','PerK','Order','Required','Daily','Limit','Lane','Disabled','Currency','DebitMode']),Rates:(d.rateRows||[]).map((r:Row)=>({Metric:r.Metric,Spec:r.Spec||'',Milli:Math.round(Number(r.Points)*unitScale(r.Metric))}))})
 if(kind==='types')await save(base+'/point-types/'+id,pick(['Name','CreditLimit','Disabled']))
 if(kind==='order'){await api(base+'/orders/'+d.Action,'POST',pick(['Member','Feature','OrderID','ID','Amount','Delivered']));await loadRows()}
 if(kind==='cost'){await api(base+'/attempts/'+id+'/cost','POST',pick(['Attempt','Cost','Evidence']));await loadRows()}
 if(kind==='reconcile'){await api(base+'/reconcile/'+id,'POST',pick(['Delivered','Known','Input','Output','Cached','Spec','Evidence']));await loadRows()}
 if(kind==='keys'){
  const result=await save(base+'/keys'+(newCode.value?'':'/'+id),pick(['Name','Finance','Disabled','Features','Aliases','Native']),newCode.value?'POST':'PUT')
  if(result.token){token.value=result.token}
 }
 if(kind==='administrators'){await api('/administrators/'+id,'PUT',pick(['Role','App','Password','Disabled']));await loadRows()}
 if(kind==='log-policy'){await save(base+'/log-policy',{Policy:d.Policy,Rules:d.Rules})}
  if(kind==='wallet'){await api(base+'/wallet/'+enc(d.member)+'/'+d.action,'POST',pick(['Amount','Reference','ExpiresAt','Currency']),{'Idempotency-Key':d.id});query.value=d.member;page.value=0;await loadRows();walletCurrency.value=d.Currency||walletCurrency.value;wallet.value=await api(base+'/wallet/'+enc(d.member)+'?currency='+enc(walletCurrency.value));walletMember.value=d.member}
 modal.value=false;ElMessage.success('已保存')
})}
function viewWallet(member:string,currency=walletCurrency.value){void run(async()=>{const result=await api('/apps/'+enc(appId.value)+'/wallet/'+enc(member)+'?currency='+enc(currency));query.value=member;walletCurrency.value=currency;walletMember.value=member;wallet.value=result})}
async function copy(value:string){try{await navigator.clipboard.writeText(value);ElMessage.success('已复制')}catch{ElMessage.warning('请手动复制')}}
function editLogs(){draft.value={Policy:JSON.parse(JSON.stringify(app.value.LogPolicy||{Mode:'stats',Days:7})),Rules:JSON.parse(JSON.stringify(app.value.LogRules||[]))};modalKind.value='log-policy';modal.value=true}
function addRule(){draft.value.Rules.push({Feature:appFeatures.value[0]?.id||'',Alias:appAliases.value[0]?.id||'',Policy:{Mode:'stats',Days:7}})}
function showDetails(kind:string,id:string){void run(async()=>{detail.value=await api('/apps/'+enc(appId.value)+'/'+kind+'/'+enc(id));modalKind.value=kind==='tasks'?'task-detail':'order-detail';modal.value=true})}
function manageOrder(row:Row){open('order',{Member:row.member,Feature:row.feature,OrderID:row.id,Action:'finish',ID:'',Delivered:true})}
function cancelTask(){void run(async()=>{await api('/apps/'+enc(appId.value)+'/tasks/'+enc(detail.value?.id)+'/cancel','POST',{});modal.value=false;await loadRows();ElMessage.success('取消请求已处理')})}
function showRequest(id:string){void run(async()=>{detail.value=await api('/apps/'+enc(appId.value)+'/requests/'+enc(id));modalKind.value='request-detail';modal.value=true})}
const logModes=[['off','关闭'],['stats','仅统计'],['content','统计与内容']]
const modelPages=[['connections','接入总览'],['suppliers','供应商与凭证'],['models','上游模型'],['aliases','模型别名']]
const recordColumns:Record<string,string>={app:'应用',requests:'请求数',review:'待核对',id:'请求 / 业务编号',parent:'订单号',member:'外部用户',feature:'功能',modality:'类型',state:'状态',points:'积分',supplier:'供应商',provider:'上游连接',model:'实际模型',protocol:'协议',lane:'通道',status:'HTTP',input:'输入计量',output:'输出计量',cost:'估算成本（微美元）',confirmed_cost:'核实成本（微美元）',attempt:'尝试序号',reserved:'预算占用',created:'时间',balance:'可用积分',lots:'批次数',actor:'操作人',action:'操作',target:'对象',revision:'配置版本',Username:'账号',Role:'身份',App:'所属应用',Disabled:'停用',MustChange:'待改密',seq:'流水号',event:'事件',currency:'积分类型',due:'应扣积分',mode:'扣费模式',log_mode:'记录方式',alias:'模型别名',cached:'缓存计量',provider_usage:'厂商报告用量',expires:'过期时间',key_id:'调用 Key 编号',pricing:'计价快照',usage_milli:'实际千分积分',expected_milli:'预估千分积分'}
const stateLabels:Row={paid:'已扣费',done:'已完成',held:'已预留',sent:'调用中',review:'待核对',released:'已释放',refunded:'已退款',recorded:'已入账'}
function display(key:string,value:any){if(value===null||value===undefined||value==='')return '—';if(key==='Role')return value==='platform'?'平台管理员':'应用管理员';if(typeof value==='object')return JSON.stringify(value);if(typeof value==='boolean')return value?'是':'否';if(['created','expires','updated'].includes(key))return new Date(value).toLocaleString();if(key==='lane')return laneOf(value);if(key==='state'||key==='event')return stateLabels[value]||value;if(key==='mode')return debitModes.find(([id])=>id===value)?.[1]||value;if(key==='log_mode')return logModes.find(([id])=>id===value)?.[1]||value;if(key==='supplier')return nameOf(data.value.suppliers,value)===value?(entries(data.value.models).find(m=>m.Supplier===value)?.SupplierName||value):nameOf(data.value.suppliers,value);if(key==='currency')return nameOf(app.value.PointTypes,value);if(key==='modality')return kindOf(value);return value}
function unitLabel(modality:string,key:string){if(modality==='chat')return key==='input'?'输入 Token':key==='cached'?'缓存 Token':'输出 Token';return recordColumns[key]}
function unitValue(row:Row,key:string){const value=row[key];if(value===null||value===undefined)return '—';if(row.modality==='chat')return value+' Token';if(key==='input'){const unit=({image:'张',video:'秒',speech:'字符',transcriptions:'秒'} as Row)[row.modality];if(unit)return value+' '+unit}return display(key,value)}
const visibleRecordKeys=computed(()=>({requests:['id','member','feature','alias','supplier','model','input','output','points','state','created'],logs:['id','member','feature','alias','supplier','model','input','output','log_mode','created','expires'],members:['member','currency','balance','lots'],attempts:['id','attempt','supplier','model','status','input','output',...(platform.value?['cost','confirmed_cost']:[]),'created']} as Record<string,string[]>)[area.value]||Object.keys(rows.value[0]||{}))
function goToWallet(){const item=detail.value?.request;if(!item)return;modal.value=false;area.value='members';page.value=0;query.value=item.member;walletCurrency.value=item.currency;void run(async()=>{await loadRows();wallet.value=await api('/apps/'+enc(appId.value)+'/wallet/'+enc(item.member)+'?currency='+enc(item.currency));walletMember.value=item.member})}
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
    <header><span>{{platformMenu.some(([id])=>id===area)?'平台管理':app.Name||'应用工作区'}}　/　<b>{{titles[area]}}</b></span><ElTag size="small" type="info">{{platform?'平台管理员':'应用管理员'}}</ElTag></header>
    <main>
      <div class="heading"><h1>{{titles[area]}}</h1><div class="actions">
        <ElButton @click="run(async()=>{await refresh();await loadRows()})" :loading="busy">刷新</ElButton>
        <ElButton v-if="['apps','suppliers','models','aliases','administrators','features','keys','types'].includes(area)" type="primary" @click="open(area)">＋ {{({apps:'新增应用',suppliers:'新增供应商',models:'新增模型',aliases:'新增别名',administrators:'新增管理员',features:'新增功能',keys:'创建 Key',types:'新增积分类型'} as Row)[area]}}</ElButton>
        <ElButton v-if="area==='orders'" type="primary" @click="open('order')">＋ 创建订单</ElButton><ElButton v-if="area==='logs'" type="primary" @click="editLogs">日志设置</ElButton>
 <ElButton v-if="area==='members'" type="primary" @click="open('wallet')">＋ 记录积分</ElButton>
      </div></div>
      <ElAlert v-if="error" :title="error" type="error" :closable="false" class="alert"/>
      <div v-if="modelPages.some(([id])=>id===area)" class="model-tabs"><ElButton v-for="[id,name] in modelPages" :key="id" :type="area===id?'primary':'default'" @click="go(id)">{{name}}</ElButton></div>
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
      <section v-else-if="area==='features'||area==='billing'" class="panel"><ElTable :data="appFeatures">
        <ElTableColumn label="功能" min-width="180"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn><ElTableColumn label="计费方式"><template #default="{row}">{{row.DebitMode==='meter'?'仅计量':(row.Order?'组合订单':row.PerK||row.Rates?.length?'按用量':'固定价')}}</template></ElTableColumn><ElTableColumn label="结算"><template #default="{row}">{{debitModes.find(([id])=>id===row.DebitMode)?.[1]||'预扣'}}</template></ElTableColumn><ElTableColumn label="积分类型"><template #default="{row}">{{nameOf(app.PointTypes,row.Currency)}}</template></ElTableColumn><ElTableColumn label="固定价 / 预算" prop="Price"/><ElTableColumn label="计价规则" min-width="165" show-overflow-tooltip><template #default="{row}"><span v-if="row.Rates?.length">{{rateMetrics.find(([id])=>id===row.Rates[0].Metric)?.[1]||row.Rates[0].Metric}} {{row.Rates[0].Milli/unitScale(row.Rates[0].Metric)}}{{row.Rates[0].Spec?' · '+row.Rates[0].Spec:''}}{{row.Rates.length>1?' +'+(row.Rates.length-1):''}}</span><span v-else>{{row.PerK?row.PerK+' 积分 / 千':'—'}}</span></template></ElTableColumn><ElTableColumn label="通道"><template #default="{row}">{{laneOf(row.Lane)}}</template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}">{{active(row.Disabled)}}</template></ElTableColumn><ElTableColumn label="操作" min-width="160"><template #default="{row}"><ElButton link type="primary" @click="open('features',row)">编辑</ElButton><ElButton v-if="area==='billing'" link type="primary" @click="openQuote(row)">试算</ElButton><ElButton link type="primary" @click="featureId=row.id;go('routing')">功能路由</ElButton></template></ElTableColumn>
      </ElTable></section>
      <template v-else-if="area==='routing'">
        <section class="routing-picker"><div><label>业务功能</label><ElSelect v-model="featureId" placeholder="选择功能"><ElOption v-for="f in appFeatures" :key="f.id" :label="f.Name+' · '+f.id" :value="f.id"/></ElSelect></div><div><label>公开模型别名</label><ElSelect v-model="aliasId" placeholder="选择模型"><ElOption v-for="a in appAliases" :key="a.id" :label="a.Name+' · '+a.id" :value="a.id"/></ElSelect></div></section>
        <section class="panel" v-if="feature&&alias">
          <div class="panel-head"><div><h2>上游调用顺序</h2><small class="sub">{{routeConfigured?'已启用':'未绑定'}} · {{laneOf(feature.Lane)}}</small></div><div class="actions"><ElButton @click="modalKind='contract';modal=true">调用参数</ElButton><ElButton v-if="endpoint" :disabled="!routeConfigured||routeDirty||feature.Disabled||alias.Disabled||app.Disabled||!currentOrder.some(id=>data.models[id]?.Available)" @click="openInvocation">测试调用</ElButton><ElButton v-if="routeConfigured" @click="saveRoute(true)" :disabled="busy">解除功能绑定</ElButton><ElButton type="primary" @click="saveRoute()" :disabled="busy||!currentOrder.length||(!routeDirty&&routeConfigured)">{{routeConfigured?'保存顺序':'启用调用'}}</ElButton></div></div>
          <ElTable :data="currentOrder.map(id=>({id,...data.models[id]}))"><ElTableColumn type="index" label="顺序" width="90"/><ElTableColumn label="供应商" prop="SupplierName" min-width="150"/><ElTableColumn label="实际模型" prop="Model" min-width="220"/><ElTableColumn label="状态" width="105"><template #default="{row}"><ElTag :type="row.Available?'success':'info'">{{availability(row)}}</ElTag></template></ElTableColumn><ElTableColumn label="调整" width="210"><template #default="{$index}"><ElButton link type="primary" :disabled="$index===0" @click="move($index,0)">置顶</ElButton><ElButton link type="primary" :disabled="$index===0" @click="move($index,$index-1)">上移</ElButton><ElButton link type="primary" :disabled="$index===currentOrder.length-1" @click="move($index,$index+1)">下移</ElButton></template></ElTableColumn></ElTable>
        </section><div v-else class="panel empty">请选择已授权的别名与业务功能。</div>
        <section v-if="feature&&alias" class="panel"><div class="panel-head"><h2>最近调用</h2><ElButton @click="run(loadRecent)">刷新</ElButton></div><ElTable :data="recent" empty-text="暂无调用"><ElTableColumn label="时间" min-width="160"><template #default="{row}">{{display('created',row.created)}}</template></ElTableColumn><ElTableColumn label="请求号" prop="id" min-width="140" show-overflow-tooltip/><ElTableColumn label="命中供应商"><template #default="{row}">{{display('supplier',row.supplier)}}</template></ElTableColumn><ElTableColumn label="实际模型" prop="model" min-width="130"/><ElTableColumn label="积分" prop="points"/><ElTableColumn label="状态"><template #default="{row}">{{display('state',row.state)}}</template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="showRequest(row.id)">详情</ElButton></template></ElTableColumn></ElTable></section>
      </template>
      <section v-else-if="area==='types'" class="panel"><ElTable :data="pointTypes"><ElTableColumn label="积分类型"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn><ElTableColumn label="每会员后扣授信" prop="CreditLimit"/><ElTableColumn label="状态"><template #default="{row}">{{active(row.Disabled)}}</template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="open('types',row)">编辑</ElButton></template></ElTableColumn></ElTable></section>
 <section v-else-if="area==='keys'" class="panel"><ElTable :data="keyList"><ElTableColumn label="Key" min-width="180"><template #default="{row}"><b>{{row.Name}}</b><small class="sub">{{row.id}}</small></template></ElTableColumn><ElTableColumn label="权限"><template #default="{row}">{{row.Finance?'财务':row.Native?'模型调用 / 原生':'模型调用'}}</template></ElTableColumn><ElTableColumn label="功能范围"><template #default="{row}">{{row.Features?.join('、')||'全部'}}</template></ElTableColumn><ElTableColumn label="别名范围"><template #default="{row}">{{row.Aliases?.join('、')||'全部授权'}}</template></ElTableColumn><ElTableColumn label="状态"><template #default="{row}">{{active(row.Disabled)}}</template></ElTableColumn><ElTableColumn label="操作"><template #default="{row}"><ElButton link type="primary" @click="open('keys',row)">{{row.Legacy?'停用':'管理'}}</ElButton></template></ElTableColumn></ElTable></section>
      <template v-else>
        <div v-if="['orders','members','requests','attempts','logs','tasks'].includes(area)" class="filter"><ElInput v-model="query" placeholder="输入用户 ID / 请求号 / 订单号" clearable @keyup.enter="searchRecords"/><ElButton @click="searchRecords">查询</ElButton><ElButton v-if="area==='members'&&query" @click="viewWallet(query)">查询钱包</ElButton></div>
        <div v-if="area==='overview'" class="stats"><div><small>应用总数</small><strong>{{Object.keys(data.apps).length}}</strong></div><div><small>今日调用</small><strong>{{rows.reduce((n,r)=>n+Number(r.requests||0),0)}}</strong></div><div><small>待核对</small><strong>{{rows.reduce((n,r)=>n+Number(r.review||0),0)}}</strong></div><div><small>今日成本（美元）</small><strong>{{(rows.reduce((n,r)=>n+Number(r.cost||0),0)/1000000).toFixed(4)}}</strong></div></div>
        <section class="panel"><ElTable :data="rows" empty-text="暂无记录">
          <ElTableColumn v-for="key in visibleRecordKeys" :key="key" :label="recordColumns[key]||key" :min-width="['created','expires'].includes(key)?165:key==='id'?145:105" show-overflow-tooltip><template #default="{row}">{{['input','cached','output'].includes(key)?unitValue(row,key):display(key,row[key])}}</template></ElTableColumn>
          <ElTableColumn v-if="area==='administrators'||area==='members'||area==='logs'||area==='tasks'||area==='orders'||['requests','attempts'].includes(area)" label="操作" min-width="90"><template #default="{row}"><ElButton v-if="area==='administrators'" link type="primary" :disabled="row.Username===person.Username" @click="open('administrators',row)">管理</ElButton><ElButton v-else-if="area==='logs'" link type="primary" @click="showRequest(row.id)">详情</ElButton><template v-else-if="area==='orders'"><ElButton link type="primary" @click="showDetails('orders',row.id)">详情</ElButton><ElButton link type="primary" :disabled="row.state!=='held'" @click="manageOrder(row)">处理</ElButton></template><ElButton v-else-if="area==='tasks'" link type="primary" @click="showDetails('tasks',row.id)">详情</ElButton><template v-else-if="['attempts','requests'].includes(area)"><ElButton link type="primary" @click="showRequest(row.id)">详情</ElButton><ElButton v-if="platform&&area==='attempts'" link type="primary" :disabled="['held','sent'].includes(row.state)" @click="open('cost',{id:row.id,Attempt:row.attempt,Cost:row.confirmed_cost??row.cost??0})">成本核对</ElButton><ElButton v-if="platform&&area==='requests'&&row.state==='review'" link type="primary" @click="open('reconcile',row)">核对</ElButton></template><ElButton v-else link type="primary" @click="viewWallet(row.member,row.currency)">详情</ElButton></template></ElTableColumn>
        </ElTable><div v-if="['orders','members','requests','attempts','logs','tasks'].includes(area)" class="pagination"><small>第 {{page+1}} 页 · {{rows.length}} 条记录</small><ElButton v-if="['requests','attempts','members','logs'].includes(area)" :disabled="!rows.length" @click="exportCSV(rows,visibleRecordKeys,area+'-'+appId+'-'+(page+1))">导出本页 CSV</ElButton><ElButton :disabled="page===0||busy" @click="changePage(-1)">上一页</ElButton><ElButton :disabled="rows.length<100||busy" @click="changePage(1)">下一页</ElButton></div></section>
        <section v-if="wallet&&area==='members'" class="panel wallet"><div class="panel-head"><h2>{{walletMember}}　{{nameOf(app.PointTypes,walletCurrency)}} · 可用积分 {{wallet.balance}}</h2><div class="actions"><ElButton :disabled="!wallet.events?.length" @click="exportCSV(wallet.events,['id','event','points','currency','created'],walletMember+'-'+walletCurrency)">导出流水 CSV</ElButton><ElButton @click="open('wallet',{member:walletMember,Currency:walletCurrency});newCode=true">充值 / 退款 / 冲正</ElButton></div></div><div class="stats"><div v-for="account in wallet.accounts||[]" :key="account.currency" @click="viewWallet(walletMember,account.currency)" @keydown.enter="viewWallet(walletMember,account.currency)" role="button" tabindex="0" class="account-card"><small>{{account.name}} · {{account.currency}}</small><strong>{{account.settled_balance}}</strong><small>可用 {{account.available}}　冻结 {{account.frozen}}</small><small>后扣在途 {{account.post_pending}}　欠款 {{account.debt}}</small></div></div><ElTable :data="wallet.events||[]"><ElTableColumn label="编号" prop="id"/><ElTableColumn label="事件"><template #default="{row}">{{display('event',row.event)}}</template></ElTableColumn><ElTableColumn label="积分" prop="points"/><ElTableColumn label="时间" min-width="155"><template #default="{row}">{{display('created',row.created)}}</template></ElTableColumn></ElTable></section>
      </template>
    </main>
  </div>
</div>

<ElDialog v-model="modal" :title="modalKind==='password'?'修改密码':modalKind==='contract'?'调用参数':modalKind==='invoke'?'测试调用':modalKind==='quote'?'计费试算':modalKind==='wallet'?'积分操作':modalKind==='order'?'业务订单':modalKind==='order-detail'?'订单详情':modalKind==='task-detail'?'媒体任务详情':modalKind==='cost'?'上游成本核对':modalKind==='reconcile'?'请求对账':modalKind==='log-policy'?'日志设置':modalKind==='request-detail'?'调用详情':(newCode?'新增':'编辑')+(titles[modalKind]||'') " :width="modalKind==='request-detail'?'min(1050px, 94vw)':'min(680px, 94vw)'" destroy-on-close :show-close="!(modalKind==='invoke'&&busy)" :close-on-click-modal="!(modalKind==='invoke'&&busy)" :close-on-press-escape="!(modalKind==='invoke'&&busy)" @closed="invocation.key='';invocationResult='';invocationText=''">
  <ElForm v-if="modalKind==='password'" label-position="top" @submit.prevent="changePassword"><ElFormItem label="当前密码"><ElInput type="password" v-model="passwords.Current" show-password/></ElFormItem><ElFormItem label="新密码"><ElInput type="password" v-model="passwords.Password" show-password/></ElFormItem><ElButton type="primary" native-type="submit" :loading="busy">保存</ElButton></ElForm>
  <div v-else-if="modalKind==='contract'"><pre>POST {{gatewayOrigin}}{{endpoint}}
Authorization: Bearer &lt;应用 Key&gt;
X-Feature-Code: {{featureId}}
X-External-User-Id: &lt;外部用户 ID&gt;
Idempotency-Key: &lt;业务请求号&gt;
{{JSON.stringify({...exampleBody(),...(feature?.Order?{order_id:"订单号"}:{})},null,2)}}</pre><template v-for="id in currentOrder" :key="id"><pre v-if="app.NativeSuppliers?.includes(data.models[id]?.Supplier)&& (data.models[id]?.NativePath||data.models[id]?.Path)">POST /native/{{data.models[id].Supplier}}{{data.models[id].NativePath||data.models[id].Path}}
X-Model-Alias: {{aliasId}}</pre></template><ElButton @click="modal=false">关闭</ElButton></div>
  <div v-else-if="modalKind==='order-detail'||modalKind==='task-detail'"><ElTable :data="Object.entries(detail||{}).filter(([k])=>!['children','result'].includes(k)).map(([k,v])=>({key:recordColumns[k]||k,value:String(v??'—')}))"><ElTableColumn label="字段" prop="key"/><ElTableColumn label="内容" prop="value"/></ElTable><ElTable v-if="detail?.children" :data="detail.children"><ElTableColumn label="子请求" prop="id"/><ElTableColumn label="类型" prop="kind"/><ElTableColumn label="状态" prop="state"/><ElTableColumn label="千分积分" prop="usage_milli"/></ElTable><pre v-if="detail?.result">{{JSON.stringify(detail.result,null,2)}}</pre><div class="dialog-actions"><ElButton v-if="modalKind==='task-detail'&&detail?.status==='running'" @click="cancelTask">取消任务</ElButton><ElButton @click="modal=false">关闭</ElButton></div></div>
  <ElForm v-else-if="modalKind==='invoke'" label-position="top" :disabled="busy" @submit.prevent="invoke">
    <ElAlert title="将通过当前应用路由发起实际模型请求，并按该功能规则计费。" type="warning" :closable="false" class="alert"/>
    <div class="form-grid"><ElFormItem label="业务功能"><ElInput :model-value="featureId" readonly/></ElFormItem><ElFormItem label="模型别名"><ElInput :model-value="aliasId" readonly/></ElFormItem><ElFormItem label="应用调用 Key" class="wide"><ElInput v-model="invocation.key" type="password" autocomplete="off" show-password/></ElFormItem><ElFormItem label="外部用户 ID"><ElInput v-model="invocation.member"/></ElFormItem><ElFormItem label="请求号（幂等）"><ElInput v-model="invocation.id"/></ElFormItem><ElFormItem v-if="feature?.Order" label="已有订单号" class="wide"><ElInput v-model="invocation.order"/></ElFormItem><ElFormItem v-if="alias?.Kind==='chat'" label="流式输出"><ElSwitch v-model="invocation.stream"/></ElFormItem><ElFormItem v-if="alias?.Kind==='chat'" label="最大输出 Token"><ElInputNumber v-model="invocation.maxTokens" :min="1" :max="2048" :step="32"/></ElFormItem><ElFormItem v-if="alias?.Kind==='chat'" label="输入内容" class="wide"><ElInput v-model="invocation.prompt" type="textarea" :rows="4"/></ElFormItem><ElFormItem v-else label="请求参数（JSON）" class="wide"><ElInput v-model="invocation.payload" type="textarea" :rows="8"/></ElFormItem></div>
    <div v-if="invocationText" class="stream-result"><h2>模型输出</h2><pre aria-live="polite">{{invocationText}}</pre></div><div v-if="invocationResult"><h2>调用结果</h2><pre>{{invocationResult}}</pre></div><div class="dialog-actions"><ElButton :disabled="busy" @click="modal=false">关闭</ElButton><ElButton type="primary" native-type="submit" :loading="busy">发送请求</ElButton></div>
  </ElForm>
  <ElForm v-else-if="modalKind==='quote'" label-position="top" @submit.prevent="calculateQuote">
    <h2>{{quoteFeature?.Name}} · {{quoteFeature?.id}}</h2><div class="form-grid"><ElFormItem label="计量类型"><ElSelect v-model="quoteInput.Kind" @change="resetQuoteKind"><ElOption v-for="[id,name] in [...kinds,...(quoteFeature?.Order?[['business_event','业务项目']]:[])]" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem><ElFormItem v-if="quoteInput.Kind!=='chat'" label="规格 / 业务项目编码"><ElInput v-model="quoteInput.Spec" placeholder="如 1080p、1024x1024"/></ElFormItem><ElFormItem :label="quoteInput.Kind==='chat'?'输入 Token':'计量数量'"><ElInputNumber v-model="quoteInput.Input" :min="0" :max="1000000000"/></ElFormItem><ElFormItem v-if="quoteInput.Kind==='chat'" label="缓存输入 Token"><ElInputNumber v-model="quoteInput.Cached" :min="0" :max="quoteInput.Input"/></ElFormItem><ElFormItem v-if="quoteInput.Kind==='chat'" label="输出 Token"><ElInputNumber v-model="quoteInput.Output" :min="0" :max="1000000000"/></ElFormItem></div>
    <div v-if="quoteResult" class="panel"><small class="sub">{{display('currency',quoteResult.currency)}} · {{display('mode',quoteResult.mode)}} · 配置版本 {{quoteResult.revision}}</small><h2>{{quoteResult.order?'组合订单试算':'单次应扣'}} {{quoteResult.points}} 积分</h2><small v-if="quoteResult.order" class="sub">订单预算 {{quoteResult.budget}} · 本项目精确用量积分 {{quoteResult.usage_milli/1000}}，订单交付时合并结算。</small></div><div class="dialog-actions"><ElButton @click="modal=false">关闭</ElButton><ElButton type="primary" native-type="submit" :loading="busy">试算</ElButton></div>
  </ElForm>
  <div v-else-if="modalKind==='request-detail'&&detail?.request">
    <div class="panel-head"><div><h2>{{detail.request.id}}</h2><small class="sub">{{display('state',detail.request.state)}} · {{display('currency',detail.request.currency)}} · {{display('mode',detail.request.mode)}} · {{detail.request.points}} 积分</small></div><div class="actions"><ElButton v-if="['image','video','speech','transcriptions'].includes(detail.request.modality)" @click="showDetails('tasks',detail.request.id)">媒体任务</ElButton><ElButton @click="goToWallet">查看会员钱包</ElButton></div></div>
    <div class="trace-grid"><div v-for="key in ['member','feature','alias','key_id','parent','revision','created','due','usage_milli','expected_milli']" :key="key"><small>{{recordColumns[key]}}</small><b>{{display(key,detail.request[key])}}</b></div></div>
    <h2 class="detail-title">上游调用尝试</h2><ElTable :data="detail.attempts||[]"><ElTableColumn label="序号" prop="attempt" width="65"/><ElTableColumn label="供应商" min-width="110"><template #default="{row}">{{display('supplier',row.supplier)}}</template></ElTableColumn><ElTableColumn label="实际模型" prop="model" min-width="140"/><ElTableColumn label="协议" prop="protocol" min-width="130"/><ElTableColumn label="HTTP" prop="status" width="80"/><ElTableColumn v-for="key in ['input','cached','output']" :key="key" :label="unitLabel(detail.request.modality,key)" min-width="95"><template #default="{row}">{{unitValue({...row,modality:detail.request.modality},key)}}</template></ElTableColumn><ElTableColumn v-if="platform" label="估算成本（微美元）" prop="cost" min-width="140"/><ElTableColumn v-if="platform" label="核实成本（微美元）" prop="confirmed_cost" min-width="140"/></ElTable>
    <h2 class="detail-title">积分流水</h2><ElTable :data="detail.events||[]"><ElTableColumn label="事件"><template #default="{row}">{{display('event',row.event)}}</template></ElTableColumn><ElTableColumn label="积分" prop="points"/><ElTableColumn label="时间" min-width="150"><template #default="{row}">{{display('created',row.created)}}</template></ElTableColumn></ElTable>
    <h2 class="detail-title">计价快照</h2><div class="trace-grid"><div v-for="key in ['Currency','Mode','Price','PerK']" :key="key"><small>{{({Currency:'积分类型',Mode:'扣费模式',Price:'固定价 / 预算',PerK:'每千单位积分'} as Row)[key]}}</small><b>{{display(key==='Currency'?'currency':key==='Mode'?'mode':key,detail.request.pricing?.[key])}}</b></div></div><ElTable v-if="detail.request.pricing?.Rates?.length" :data="detail.request.pricing.Rates"><ElTableColumn label="计量项目"><template #default="{row}">{{rateMetrics.find(([id])=>id===row.Metric)?.[1]||row.Metric}}</template></ElTableColumn><ElTableColumn label="规格" prop="Spec"/><ElTableColumn label="积分单价"><template #default="{row}">{{row.Milli/unitScale(row.Metric)}}</template></ElTableColumn></ElTable>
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
      <ElFormItem v-if="modalKind!=='keys'&&modalKind!=='wallet'&&modalKind!=='reconcile'&&modalKind!=='order'&&modalKind!=='cost'" :label="modalKind==='administrators'?'管理员账号':'编码'"><ElInput v-model="draft.id" :disabled="!newCode" placeholder="稳定英文编码"/></ElFormItem>
      <ElFormItem v-if="!['administrators','wallet','reconcile','order','cost'].includes(modalKind)" label="名称"><ElInput v-model="draft.Name" :disabled="draft.Legacy"/></ElFormItem>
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
 <ElFormItem v-if="draft.Kind==='video'" label="支持音频控制"><ElSwitch v-model="draft.AudioControl"/></ElFormItem><ElFormItem label="通道"><ElSelect v-model="draft.Lane"><ElOption v-for="[id,name] in lanes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem>
        <ElFormItem label="上游成本计量"><ElSelect v-model="draft.CostUnit"><ElOption label="业务计量单位" value="units"/><ElOption label="厂商 Token" value="tokens"/></ElSelect></ElFormItem><ElFormItem label="单次成本预留（微美元）"><ElInputNumber v-model="draft.Cap" :min="1"/></ElFormItem><ElFormItem label="输入费率 / 千单位（微美元）"><ElInputNumber v-model="draft.Input" :min="0"/></ElFormItem><ElFormItem label="输出费率 / 千单位（微美元）"><ElInputNumber v-model="draft.Output" :min="0"/></ElFormItem><ElFormItem v-if="draft.Kind==='speech'" class="wide" label="通用音色映射（每行 别名 = 厂商音色）"><ElInput v-model="draft.voiceText" type="textarea" :rows="4"/></ElFormItem>
      </template>
      <template v-if="modalKind==='aliases'"><ElFormItem label="模型类型"><ElSelect v-model="draft.Kind" :disabled="!newCode" @change="draft.Models=[]"><ElOption v-for="[id,name] in kinds" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem><ElFormItem class="wide" label="绑定上游模型"><ElCheckboxGroup v-model="draft.Models" class="choices"><ElCheckbox v-for="m in entries(data.models).filter(x=>x.Kind===draft.Kind)" :key="m.id" :value="m.id">{{m.SupplierName}} / {{m.Model}} · {{laneOf(m.Lane)}}</ElCheckbox></ElCheckboxGroup></ElFormItem></template>
      <template v-if="modalKind==='apps'"><ElFormItem label="应用并发"><ElInputNumber v-model="draft.Limit" :min="1"/></ElFormItem><ElFormItem label="用户并发"><ElInputNumber v-model="draft.UserLimit" :min="1"/></ElFormItem><ElFormItem label="应用日预算（微美元）"><ElInputNumber v-model="draft.Daily" :min="1"/></ElFormItem><ElFormItem label="用户日预算（微美元）"><ElInputNumber v-model="draft.UserDaily" :min="1"/></ElFormItem><ElFormItem class="wide" label="受控素材域名（逗号分隔）"><ElInput v-model="draft.hostText" placeholder="assets.example.com"/></ElFormItem><ElFormItem class="wide" label="原生代理供应商授权"><ElCheckboxGroup v-model="draft.NativeSuppliers" class="choices"><ElCheckbox v-for="s in entries(data.suppliers)" :key="s.id" :value="s.id">{{s.Name}}</ElCheckbox></ElCheckboxGroup></ElFormItem><ElFormItem class="wide" label="模型别名授权"><ElCheckboxGroup v-model="draft.Grants" class="choices"><ElCheckbox v-for="a in entries(data.aliases)" :key="a.id" :value="a.id">{{a.id}} · {{a.Name}}</ElCheckbox></ElCheckboxGroup></ElFormItem></template>
      <template v-if="modalKind==='types'"><ElFormItem label="每会员后扣授信（积分）"><ElInputNumber v-model="draft.CreditLimit" :min="0"/></ElFormItem></template>
 <template v-if="modalKind==='features'"><ElFormItem label="积分类型"><ElSelect v-model="draft.Currency"><ElOption v-for="t in pointTypes" :key="t.id" :label="t.Name" :value="t.id"/></ElSelect></ElFormItem><ElFormItem label="扣费方式"><ElSelect v-model="draft.DebitMode"><ElOption v-for="[id,name] in debitModes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem><ElFormItem label="计费方式"><ElSelect v-model="draft.Order" :disabled="!newCode"><ElOption label="单次调用" :value="false"/><ElOption label="组合订单" :value="true"/></ElSelect></ElFormItem><ElFormItem label="固定价 / 预算上限"><ElInputNumber v-model="draft.Price" :min="0"/></ElFormItem><ElFormItem v-if="!draft.Order&&!draft.rateRows?.length" label="每千计量单位积分（0 为固定价）"><ElInputNumber v-model="draft.PerK" :min="0"/></ElFormItem><ElFormItem label="功能并发"><ElInputNumber v-model="draft.Limit" :min="1"/></ElFormItem><ElFormItem v-if="platform" label="通道"><ElSelect v-model="draft.Lane"><ElOption v-for="[id,name] in lanes" :key="id" :label="name" :value="id"/></ElSelect></ElFormItem><ElFormItem v-if="platform" label="功能日预算（微美元）"><ElInputNumber v-model="draft.Daily" :min="1"/></ElFormItem><ElFormItem v-if="draft.Order" class="wide" label="必需交付步骤"><ElCheckboxGroup v-model="draft.Required"><ElCheckbox v-for="[id,name] in [...kinds,['business_event','业务项目']]" :key="id" :value="id">{{name}}</ElCheckbox></ElCheckboxGroup></ElFormItem>
 <div class="wide" v-if="draft.DebitMode!=='meter'"><div class="panel-head"><h2>明细计价规则</h2><ElButton @click="draft.rateRows.push({Metric:'input_token',Spec:'',Points:1});draft.PerK=0">＋ 费率</ElButton></div>
 <div v-for="(rate,index) in draft.rateRows" :key="index" class="form-grid rule"><ElFormItem label="计量项目"><ElSelect v-model="rate.Metric"><ElOption v-for="[id,label] in rateMetrics" :key="id" :label="label" :value="id"/></ElSelect></ElFormItem><ElFormItem label="规格（可选）"><ElInput v-model="rate.Spec" placeholder="如 2048x2048、1080p 或业务项目编码"/></ElFormItem><ElFormItem label="单价积分"><ElInputNumber v-model="rate.Points" :min="0" :precision="unitScale(rate.Metric)===1?0:3"/></ElFormItem><ElButton link type="danger" @click="draft.rateRows.splice(index,1)">移除</ElButton></div></div></template>
      <template v-if="modalKind==='keys' &&!draft.Legacy"><ElFormItem label="用途"><ElSelect v-model="draft.Finance" :disabled="!newCode"><ElOption label="模型调用" :value="false"/><ElOption label="财务操作" :value="true"/></ElSelect></ElFormItem><ElFormItem v-if="!draft.Finance" label="允许原生媒体代理"><ElSwitch v-model="draft.Native"/></ElFormItem><ElFormItem v-if="!draft.Finance" class="wide" label="功能范围（未选表示全部）"><ElCheckboxGroup v-model="draft.Features"><ElCheckbox v-for="f in appFeatures" :key="f.id" :value="f.id">{{f.Name}}</ElCheckbox></ElCheckboxGroup></ElFormItem><ElFormItem v-if="!draft.Finance" class="wide" label="别名范围（未选表示全部授权）"><ElCheckboxGroup v-model="draft.Aliases"><ElCheckbox v-for="a in appAliases" :key="a.id" :value="a.id">{{a.id}}</ElCheckbox></ElCheckboxGroup></ElFormItem></template>
      <template v-if="modalKind==='administrators'"><ElFormItem label="身份"><ElSelect v-model="draft.Role"><ElOption label="平台管理员" value="platform"/><ElOption label="应用管理员" value="application"/></ElSelect></ElFormItem><ElFormItem v-if="draft.Role==='application'" label="所属应用"><ElSelect v-model="draft.App"><ElOption v-for="a in entries(data.apps)" :key="a.id" :label="a.Name" :value="a.id"/></ElSelect></ElFormItem><ElFormItem class="wide" label="初始 / 重置密码（留空保持原密码）"><ElInput v-model="draft.Password" type="password" show-password/></ElFormItem></template>
      <template v-if="modalKind==='wallet'"><ElFormItem label="积分类型"><ElSelect v-model="draft.Currency"><ElOption v-for="t in pointTypes" :key="t.id" :label="t.Name" :value="t.id"/></ElSelect></ElFormItem><ElFormItem label="外部用户 ID"><ElInput v-model="draft.member"/></ElFormItem><ElFormItem label="业务流水号（唯一）"><ElInput v-model="draft.id"/></ElFormItem><ElFormItem label="操作"><ElSelect v-model="draft.action"><ElOption label="充值 / 发放" value="grants"/><ElOption label="消费退款" value="refunds"/><ElOption label="充值冲正" value="reversals"/><ElOption label="待扣款续结" value="settlements"/></ElSelect></ElFormItem><ElFormItem v-if="draft.action==='grants'" label="积分数量"><ElInputNumber v-model="draft.Amount" :min="1"/></ElFormItem><ElFormItem v-if="draft.action==='grants'" class="wide" label="有效期（RFC3339，可选）"><ElInput v-model="draft.ExpiresAt" placeholder="2027-12-31T23:59:59+08:00"/></ElFormItem><ElFormItem v-else label="原业务编号"><ElInput v-model="draft.Reference"/></ElFormItem></template>
      <template v-if="modalKind==='order'"><ElFormItem label="操作"><ElSelect v-model="draft.Action" :disabled="newCode"><ElOption label="创建订单" value="start"/><ElOption label="追加预算" value="budget"/><ElOption label="确认交付 / 取消" value="finish"/></ElSelect></ElFormItem><ElFormItem label="外部用户 ID"><ElInput v-model="draft.Member" :disabled="!newCode"/></ElFormItem><ElFormItem label="功能"><ElSelect v-model="draft.Feature" :disabled="!newCode"><ElOption v-for="f in appFeatures.filter(x=>x.Order)" :key="f.id" :label="f.Name" :value="f.id"/></ElSelect></ElFormItem><ElFormItem v-if="draft.Action!=='start'" label="原订单号"><ElInput v-model="draft.OrderID" readonly/></ElFormItem><ElFormItem label="业务幂等编号"><ElInput v-model="draft.ID"/></ElFormItem><ElFormItem v-if="draft.Action==='budget'||draft.Action==='start'" label="预算积分（固定价留空）"><ElInputNumber v-model="draft.Amount" :min="1"/></ElFormItem><ElFormItem v-if="draft.Action==='finish'" label="确认已交付（关闭即取消）"><ElSwitch v-model="draft.Delivered"/></ElFormItem></template>
 <template v-if="modalKind==='cost'"><ElFormItem label="尝试编号"><ElInputNumber v-model="draft.Attempt" :min="1" disabled/></ElFormItem><ElFormItem label="已核实成本（微美元）"><ElInputNumber v-model="draft.Cost" :min="0"/></ElFormItem><ElFormItem class="wide" label="账单或对账依据"><ElInput v-model="draft.Evidence" type="textarea"/></ElFormItem></template><template v-if="modalKind==='reconcile'"><ElFormItem label="业务已交付"><ElSwitch v-model="draft.Delivered"/></ElFormItem><ElFormItem label="上游用量已确认"><ElSwitch v-model="draft.Known"/></ElFormItem><ElFormItem label="输入用量"><ElInputNumber v-model="draft.Input" :min="0"/></ElFormItem><ElFormItem label="输出用量"><ElInputNumber v-model="draft.Output" :min="0"/></ElFormItem><ElFormItem label="缓存输入 Token"><ElInputNumber v-model="draft.Cached" :min="0"/></ElFormItem><ElFormItem label="规格"><ElInput v-model="draft.Spec"/></ElFormItem><ElFormItem class="wide" label="核对依据"><ElInput v-model="draft.Evidence" type="textarea"/></ElFormItem></template>
 <ElFormItem v-if="!['wallet','reconcile','order','cost'].includes(modalKind)" label="停用"><ElSwitch v-model="draft.Disabled"/></ElFormItem>
    </div>
    <div class="dialog-actions"><ElButton @click="modal=false">取消</ElButton><ElButton type="primary" native-type="submit" :loading="busy">保存</ElButton></div>
  </ElForm>
</ElDialog>
<ElDialog :model-value="!!token" title="应用 Key" width="min(600px, 94vw)" :show-close="false"><p>请保存此密钥，关闭后无法再次查看。</p><ElInput :model-value="token" readonly/><div class="dialog-actions"><ElButton @click="copy(token)">复制</ElButton><ElButton type="primary" @click="token=''">已保存</ElButton></div></ElDialog>
</template>

<style>
:root{font-family:system-ui,-apple-system,"Segoe UI",Arial,sans-serif;color:#1c304a;background:#f4f6f8;font-size:14px;--el-color-primary:#315fa8}
*{box-sizing:border-box}body{margin:0}button{font:inherit}h1,h2,p{margin:0}.shell{display:flex;min-height:100vh}.sidebar{width:224px;flex:none;position:sticky;top:0;height:100vh;background:#f9fafc;border-right:1px solid #dbe3ed;display:flex;flex-direction:column;padding:24px 12px 12px}.brand{display:flex;gap:11px;align-items:center;padding:0 8px 22px}.logo{display:grid;place-items:center;width:37px;height:37px;background:#244b84;color:white;border-radius:10px;font-size:20px;font-weight:800}.brand b{font-size:18px;letter-spacing:-.5px}.brand small,.account small{display:block;color:#8192a6;font-size:12px;margin-top:2px}.sidebar nav{overflow-x:hidden;overflow-y:auto;flex:1;min-height:0;scrollbar-width:none}.sidebar nav::-webkit-scrollbar{display:none}.sidebar nav p{font-size:12px;color:#647892;margin:18px 11px 7px;font-weight:600}.sidebar nav button{display:flex;align-items:center;gap:11px;width:100%;background:none;border:0;text-align:left;color:#304661;border-radius:7px;padding:11px 12px;cursor:pointer}.sidebar nav button.selected{background:#e4edf9;color:#24589f;font-weight:700}.sidebar nav button:hover:not(:disabled){background:#eef3f9}.sidebar nav button:disabled{opacity:.4;cursor:default}.nav-icon{color:#6781a3}.sidebar nav .workspace{margin:0 5px 8px;width:calc(100% - 10px)}.workspace-name{padding:11px;color:#315fa8;font-weight:700;overflow-wrap:anywhere}.account{border-top:1px solid #dbe3ed;display:flex;gap:9px;padding:13px 3px 2px;align-items:center}.avatar{background:#e7edf5;border-radius:50%;width:33px;height:33px;display:grid;place-items:center}.account b{font-size:13px}.link{border:0;background:transparent;color:#315fa8;font-size:12px;cursor:pointer;padding:3px 0}.exit{margin-left:auto}.main-wrap{min-width:0;flex:1}.main-wrap header{height:68px;background:white;border-bottom:1px solid #e0e6ef;display:flex;align-items:center;justify-content:space-between;gap:12px;padding:0 34px;color:#74869e;font-size:13px}.main-wrap header b{color:#243b56}main{max-width:1460px;margin:auto;padding:30px 34px 70px}.heading,.panel-head{display:flex;justify-content:space-between;align-items:center;gap:12px}.heading{margin-bottom:24px}h1{font-size:25px;line-height:1.4;color:#172e48;letter-spacing:-.6px}h2{font-size:16px}.actions{display:flex;gap:5px;flex-wrap:wrap}.panel{background:white;border:1px solid #dce4ed;border-radius:12px;overflow:hidden;padding:18px 20px;margin-bottom:18px;box-shadow:0 3px 14px #263b5010}.panel-head{margin-bottom:15px}.sub{display:block;color:#70839c;font-size:12px;margin-top:4px}.tags{display:flex;gap:6px;flex-wrap:wrap}.routing-picker{display:grid;grid-template-columns:1fr 1fr;gap:16px;margin-bottom:22px}.routing-picker label{display:block;color:#4b637f;font-weight:600;margin-bottom:8px}.routing-picker .el-select{width:100%}.form-grid{display:grid;grid-template-columns:1fr 1fr;gap:0 18px}.form-grid .wide{grid-column:1/-1}.form-grid .el-input-number,.form-grid .el-select{width:100%}.choices{display:flex;flex-direction:column;max-height:245px;overflow:auto}.dialog-actions{display:flex;justify-content:flex-end;gap:8px;margin-top:18px}.filter{display:flex;gap:8px;margin-bottom:18px;max-width:600px}.alert{margin-bottom:15px}.stats{display:grid;grid-template-columns:repeat(4,1fr);gap:14px;margin-bottom:18px}.account-card{cursor:pointer}.stats div{background:white;border:1px solid #dce4ed;border-radius:10px;padding:18px}.stats small{color:#7287a0;display:block}.stats strong{font-size:28px;display:block;margin-top:10px;color:#183f72}.detail-title{margin-top:18px}.rule{border-bottom:1px solid #dde4ee;padding:10px 0}.empty{padding:40px;text-align:center;color:#75859b}.auth{min-height:100vh;display:grid;place-items:center;background:#eef3f9}.auth-card{width:min(430px,92vw);background:white;padding:36px;border:1px solid #dce4ed;border-radius:15px;box-shadow:0 14px 48px #203b6215}.auth-card h1{margin-bottom:22px}.auth-card .el-alert{margin-top:18px}pre{white-space:pre-wrap;background:#edf3fc;color:#244b84;padding:18px;border-radius:8px;line-height:1.8}.el-table th.el-table__cell{background:#f5f8fc;color:#536a85}.el-table td.el-table__cell{padding:12px 0}.el-dialog__body{max-height:76vh;overflow:auto}
@media(max-width:900px){.sidebar{width:185px}main{padding:24px 18px}.main-wrap header{padding:0 18px}.stats{grid-template-columns:1fr 1fr}.heading{align-items:flex-start;flex-wrap:wrap}.form-grid{gap:0 12px}}
@media(max-width:640px){.shell{display:block}.sidebar{position:static;width:100%;height:auto}.sidebar nav{display:flex;flex-wrap:wrap}.sidebar nav p,.workspace-name{width:100%}.sidebar nav button{width:auto;padding:8px 10px}.account{margin-top:7px}.brand{padding-bottom:8px}.routing-picker,.form-grid{grid-template-columns:1fr}.panel-head{flex-wrap:wrap}.panel{padding:12px}.main-wrap header{height:auto;padding:12px 18px}}
.pagination{display:flex;justify-content:flex-end;align-items:center;gap:8px;margin-top:14px}.pagination small{color:#74869e;margin-right:auto}.model-tabs{display:flex;gap:6px;flex-wrap:wrap;margin-bottom:18px}.model-tabs .el-button{margin-left:0}.connection-apps{margin-top:20px}.trace-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(160px,1fr));gap:8px;margin:12px 0}.trace-grid div{padding:10px 12px;background:#f5f8fc;border-radius:7px;min-width:0}.trace-grid small{display:block;color:#74869e;margin-bottom:4px}.trace-grid b{display:block;overflow-wrap:anywhere}</style>
