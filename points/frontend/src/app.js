import { $, esc, num, icon, brand } from './components.js'
import { createClient, uid } from './api.js'

const titles = {admins:'后台管理员',home:'运营概览',accounts:'会员账户',lots:'发放批次',orders:'消费订单',movements:'积分流水',currencies:'积分类型',plans:'计价方案',keys:'接口接入'}
const labels = {open:'预留',charge:'直接消费',grant:'发放积分',reverse:'撤销发放',refund:'退款',increase:'追加预算',settle:'结算',cancel:'取消订单',item:'登记用量'}
const states = {open:'进行中',settled:'已结算',cancelled:'已取消',partial:'部分退款',refunded:'已退款',pending:'待补足'}
const sources = {gift:'活动赠送',membership:'会员发放',purchase:'充值到账'}
const modes = {pre:'预扣',post:'后付'}
const scopes = {read:'只读',spend:'查询与消费',fund:'查询与入账',all:'全部业务接口'}
const btn = (act,text,style='',key='') => `<button type="button" class="`+style+`" data-act="`+act+`" data-key="`+esc(key)+`">`+text+`</button>`
const link = (act,text,key) => btn(act,text,'link',key)
const tag = (v,c='') => `<span class="tag `+c+`">`+esc(v)+`</span>`
const statusTag = s => tag(states[s],({settled:'good',pending:'wait',open:'info',partial:'wait'})[s])
const time = t => t ? new Date(t).toLocaleString('sv-SE',{timeZone:'UTC'}).slice(0,16) : '长期有效'
const opts = (m,v) => Object.entries(m).map(([k,t])=>`<option value="`+esc(k)+`" `+(k===v?'selected':'')+`>`+esc(t)+`</option>`).join('')
const tbl = (h,rows) => `<div class="scroll"><table><thead><tr>`+h.map(x=>'<th>'+x+'</th>').join('')+'</tr></thead><tbody>'+
  (rows.length ? rows.map(r=>'<tr>'+r.map(c=>'<td>'+c+'</td>').join('')+'</tr>').join('') : `<tr><td class="empty" colspan="`+h.length+`">暂无记录</td></tr>`)+'</tbody></table></div>'
let apps=[], app='', page='home', currency='', currencies=[], plans=[], query='', offset=0, revision=0, timer
const types = (enabled=false) => Object.fromEntries(currencies.filter(c=>!enabled||!c.disabled).map(c=>[c.code,c.name]))
const cname = c => esc(types()[c]||c)
const dialog = $('#dialog')
function notify(t){
  $('#notice').textContent=t
  clearTimeout(timer)
  timer=setTimeout(()=>$('#notice').textContent='',3600)
}
const { request, api } = createClient(() => app, login)
const roles = {platform:'平台管理员', application:'应用管理员'}
let me, administrators=[]
const appOptions = () => Object.fromEntries(apps.map(a=>[a.id,a.name+' · '+a.id]))

function login(message=''){
  revision++
  dialog.close()
  me=null
  apps=[]
  administrators=[]
  app=''
  $('#shell').innerHTML='<div class="login-wrap"><form class="login">'+brand+
    '<h1>登录积分管理台</h1><p>使用平台管理员或应用管理员账号登录。</p>'+
    '<label>管理员账号<input name="username" required autocomplete="username" autofocus></label>'+
    '<label>密码<input name="password" type="password" required autocomplete="current-password"></label>'+
    '<div class="error" role="alert"></div><button class="primary">登录</button></form></div>'
  $('.error').textContent=message
  $('.login').onsubmit=async e=>{
    e.preventDefault()
    const form=e.target
    const button=form.querySelector('button')
    button.disabled=true
    try {
      await request('/admin/login',{username:form.username.value.trim(),password:form.password.value})
      await init()
    } catch(err) {
      if($('.login .error')) $('.login .error').textContent=err.message
      else notify(err.message)
    } finally {button.disabled=false}
  }
}

function passwordFields(){
  return '<label>当前密码<input type="password" name="current" required autocomplete="current-password"></label>'+
    '<label>新密码（12 至 72 字节）<input type="password" name="password" required autocomplete="new-password"></label>'+
    '<label>确认新密码<input type="password" name="confirm" required autocomplete="new-password"></label>'
}
async function changePassword(data){
  if(data.password!==data.confirm) throw Error('两次输入的新密码不一致')
  await request('/admin/password',{current:data.current,password:data.password})
  login('密码已更新，请使用新密码登录')
  return true
}
function firstPassword(){
  $('#shell').innerHTML='<div class="login-wrap"><form class="login">'+brand+
    '<h1>修改临时密码</h1><p>账号 '+esc(me.username)+' 首次使用前需要设置新密码。</p>'+
    passwordFields()+'<div class="error" role="alert"></div><button class="primary">确认修改</button>'+
    link('logout','退出登录')+'</form></div>'
  $('.login').onsubmit=async e=>{
    e.preventDefault()
    try{await changePassword(Object.fromEntries(new FormData(e.target)))}
    catch(err){if($('.error'))$('.error').textContent=err.message}
  }
}

async function init(preferred){
  me=await request('/admin/me')
  if(me.must_change)return firstPassword()
  apps=await request('/admin/apps')
  const platform=me.role==='platform'
  app=preferred||apps[0]?.id||''
  const nav=Object.keys(titles).filter(k=>platform||k!=='admins').map(k=>
    (k==='admins'?'<div>平台管理</div>':k==='home'?'<div>积分管理</div>':k==='currencies'?'<div>应用配置</div>':'')+
    btn('nav',icon(k==='admins'?'accounts':k)+titles[k],'',k)).join('')
  $('#shell').innerHTML='<aside>'+brand+'<nav>'+nav+'</nav>'+
    '<div class="foot"><span><i>'+(platform?'平':'应')+'</i><b>'+esc(me.username)+'<small>'+roles[me.role]+'</small></b></span>'+
    '<div class="row">'+link('password','修改密码')+link('logout',icon('out')+'退出')+'</div></div></aside>'+
    '<main><header><div class="tools"><select id="app" aria-label="当前应用" '+(platform?'':'disabled')+'>'+
    opts(appOptions(),app)+'</select>'+(platform?btn('newApp',icon('add')+'应用'):'')+
    '</div><div class="tools">'+link('refresh',icon('refresh')+'刷新')+'<small>时间均为 UTC</small></div></header><div id="content"></div></main>'
  $('#app').onchange=e=>{app=e.target.value;currency='';go('home')}
  currency=''
  go('home')
}

async function adminView(local,el){
  const list=await request('/admin/administrators')
  if(local!==revision)return
  administrators=list
  const table=tbl(['管理员账号','角色','管理范围','状态','操作'],list.map(a=>[
    esc(a.username)+(a.username===me.username?' '+tag('本人','info'):''),
    roles[a.role],a.role==='platform'?'全部应用':esc(appOptions()[a.app]||a.app),
    a.disabled?tag('已停用'):a.must_change?tag('待改密','wait'):tag('正常','good'),
    a.username===me.username?link('password','修改密码'):link('adminEdit','管理',a.username)
  ]))
  el.innerHTML='<div class="head"><div><h1>后台管理员</h1><p>平台管理员管理全部应用，应用管理员只管理绑定的一个应用。</p></div>'+
    btn('adminEdit',icon('add')+'新增管理员','primary')+'</div><div class="panel">'+table+'</div>'
}

function adminForm(username){
  const user=administrators.find(a=>a.username===username)
  const role=user?.role || 'application'
  const html=field('username','管理员账号',username,'text',user?'readonly':'required maxlength="128" autocomplete="off"')+
    select('role','角色',roles,role)+'<div id="binding"></div>'+
    select('disabled','状态',{no:'启用',yes:'停用'},user?.disabled?'yes':'no')+
    field('password',user?'重置密码（留空保留原密码）':'临时密码（12 至 72 字节）','','password',
      (user?'':'required ')+'autocomplete="new-password"')+
    '<p>新建或重置密码后，首次登录必须改密。编辑账号后，原会话会失效。</p>'
  modal(user?'管理账号':'新增管理员',html,user?'保存修改':'创建账号',async data=>{
    const url='/admin/administrators'+(user?'/'+encodeURIComponent(username):'')
    await request(url,data)
    notify(user?'已保存管理员设置':'已创建管理员')
  })
  const roleSelect=$('dialog [name=role]')
  roleSelect.onchange=()=>{
    $('#binding').innerHTML=roleSelect.value==='application'
      ? select('app','绑定应用',{'':'请选择应用',...appOptions()},user?.app||'')
        +'<p>可操作该应用的积分、订单、计价方案及业务密钥。</p>'
      : '<p>可管理全部应用和所有后台管理员。</p>'
  }
  roleSelect.onchange()
}

function go(k,q=''){
  page=k;query=q;offset=0
  render()
}
function metric(label,n,desc,iconName){
  return '<div class="metric"><div class="row">'+label+icon(iconName)+'</div><strong>'+num(n)+'</strong><small>'+desc+'</small></div>'
}
function chart(days){
  const max=Math.ceil(Math.max(4,...days.flatMap(d=>[d.issued,d.spent]))/4)*4
  return '<section class="panel pad"><div class="row"><h2>近 7 天积分变动</h2><small class="legend"><span>发放</span><span>消费（退款前）</span></small></div><div class="plot">'+
    [0,1,2,3,4].map(i=>`<div class="axis" style="bottom:`+i*25+`%"><span>`+num(max*i/4)+`</span></div>`).join('')+
    days.map(d=>`<div class="bars" tabindex="0" role="img" aria-label="`+d.day+' 发放 '+num(d.issued)+' · 消费 '+num(d.spent)+`"><div class="bar" style="height:`+d.issued*100/max+`%"></div><div class="bar" style="height:`+d.spent*100/max+`%"></div><small>`+d.day+'</small></div>').join('')+'</div></section>'
}
function movements(list,short=false){
  return tbl(['时间 (UTC)','会员 ID','操作','业务编号','积分数','可用变动','可用余额',...(short?[]:['操作方','备注'])],list.map(v=>[
    time(v.created_at),esc(v.member),tag(v.state==='pending'?'待补足':labels[v.action],v.state==='pending'?'wait':v.action==='grant'?'good':'info'),
    ['grant','reverse'].includes(v.action)?esc(v.reference):link('order',esc(v.reference),v.reference),num(v.amount),
    '<b class="'+(v.delta>0?'pos':v.delta<0?'neg':'muted')+'">'+(v.delta>0?'+':'')+num(v.delta)+'</b>',num(v.available),
    ...(short?[]:[esc(v.actor),esc(v.note||'—')])
  ]))
}
function overview(summary,days,list){
  const s=summary.find(x=>x.code===currency)
  const amounts=[['预扣冻结',s.frozen],['后付在途',s.inflight],['已结算欠款',s.debt],['待补足订单',num(s.pending)+' 笔']]
  return '<div class="metrics">'+metric('可用积分',s.available,num(s.members)+' 个会员账户','currencies')+
    metric('今日发放',s.issued,'包含赠送、会员和充值','in')+metric('累计净消费',s.spent,'已扣除退款','orders')+
    metric('即将过期',s.expiring,'未来 7 天内到期','clock')+'</div><div class="duo">'+chart(days)+
    '<section class="panel pad"><div class="row"><h2>订单与额度</h2>'+link('nav','查看订单','orders')+'</div>'+
    amounts.map(([k,v])=>'<div class="row line">'+k+'<b>'+ (typeof v==='number'?num(v):v)+'</b></div>').join('')+'</section></div>'+
    '<section class="panel"><div class="pad row"><h2>最近流水</h2>'+link('nav','全部流水','movements')+'</div>'+movements(list.slice(0,6),true)+'</section>'
}
const precedence = p => p.split(',').map(k=>sources[k]).join(' → ')
function records(data){
  switch(page){
    case 'accounts':return tbl(['会员 ID','可用','预扣冻结','后付在途','占用授信','欠款','后付可用额度','7 天内到期','操作'],data.map(v=>[esc(v.member),'<b>'+num(v.available)+'</b>',num(v.frozen),num(v.inflight),num(v.credit_held),num(v.debt),num(v.capacity),num(v.expiring),link('member','流水',v.member)+link('grant','发放',v.member)]))
    case 'lots':return tbl(['发放编号','会员 ID','来源','发放','批次剩余','有效期 (UTC)','状态','操作'],data.map(v=>[esc(v.id),esc(v.member),sources[v.source],num(v.amount),num(v.remaining),time(v.expires_at),v.reversed?tag('已撤销'):v.expired?tag('已过期'):v.remaining?tag('有效','good'):tag('已用完'),!v.reversed&&v.remaining===v.amount?link('reverse','撤销',v.id):'—']))
    case 'orders':return tbl(['订单编号','会员 ID','方式','预算','应扣','已退','状态','创建时间 (UTC)','操作'],data.map(v=>[esc(v.id),esc(v.member),modes[v.mode],num(v.budget),num(v.due),num(v.refunded),statusTag(v.state),time(v.created_at),link('order','详情',v.id)]))
    case 'movements':return movements(data)
    case 'currencies':return tbl(['积分类型','扣减顺序','每人后付授信','状态','操作'],currencies.map(v=>[esc(v.name)+'<small>'+esc(v.code)+'</small>',precedence(v.priority),num(v.credit_limit),v.disabled?tag('停用'):tag('启用','good'),link('type','编辑',v.code)]))
    case 'plans':return tbl(['计价方案','积分类型','版本','方式','定价','操作'],plans.map(v=>[esc(v.name)+'<small>'+esc(v.code)+'</small>',cname(v.currency),'v'+v.version,modes[v.mode],v.fixed?num(v.fixed)+' 积分 / 次':Object.keys(v.rates).length+' 个计价项目',link('quote','试算',v.code)+link('plan','更新版本',v.code)]))
    case 'keys':return tbl(['密钥名称','编号','权限','签发时间 (UTC)','状态','操作'],data.map(v=>[esc(v.name),esc(v.id),scopes[v.scope],time(v.created_at),v.revoked?tag('已撤销'):tag('可用','good'),v.revoked?'—':link('revoke','撤销',v.id)]))
  }
}
async function render(){
  const local=++revision
  const el=$('#content')
  document.querySelectorAll('nav button').forEach(b=>b.classList.toggle('active',b.dataset.key===page))
  document.title=titles[page]+' · PointDesk'
  if(page==='admins'){
    try{await adminView(local,el)}
    catch(err){if(local===revision)el.innerHTML='<div class="panel empty">'+esc(err.message)+'</div>'}
    return
  }
  if(!app){el.innerHTML='<div class="panel empty"><h2>创建第一个业务应用</h2><p>应用之间的会员账户、积分和密钥相互独立。</p>'+btn('newApp','新建应用','primary')+'</div>';return}
  try{
    const [cs,ps] = await Promise.all([api('currencies'),api('plans')])
    if(local!==revision)return
    currencies=cs;plans=ps
    if(!cs.some(c=>c.code===currency))currency=cs[0]?.code||''
    const details={home:'按当前应用与积分类型统计',accounts:'可用余额已扣除冻结、占用和过期批次',lots:'核对充值、赠送与会员积分的去向',orders:'查看预留、用量明细、结算和退款',movements:'可用变动为本次操作引起的实际余额变化',currencies:'同一来源内，优先使用最早到期的积分',plans:'新订单使用最新版本，已有订单按原方案结算',keys:'每把密钥只可访问当前应用，请保存在业务后端'}
    let tools='',body=''
    if(page==='keys'){
      tools=btn('key',icon('add')+'签发密钥','primary')
      body='<div class="panel pad row"><div><h2>业务 API</h2><code>'+esc(location.origin)+'/api/v1</code></div><div class="tools"><a class="btn" href="/docs/api.md" target="_blank" rel="noopener">接入指南</a><a class="btn" href="/docs/openapi.json" download>下载 OpenAPI</a></div></div><div class="panel">'+records(await api('keys'))+'</div>'
    }else if(page==='currencies'||page==='plans'&&cs.length){
      tools=page==='currencies'?btn('type',icon('add')+'新增类型','primary'):btn('plan',icon('add')+'新增方案','primary')
      body='<div class="panel">'+records()+'</div>'
    }else if(!currency){
      body='<div class="panel empty"><h2>先设置积分类型</h2><p>指定扣减优先级、有效范围和后付授信。</p>'+btn('type','新增积分类型','primary')+'</div>'
    }else{
      tools='<select aria-label="积分类型" id="currency">'+opts(types(),currency)+'</select>'
      const suffix='?'+new URLSearchParams({currency,q:query,offset})
      if(page==='home'){
        tools+=btn('charge','直接消费')+btn('grant',icon('add')+'发放积分','primary')
        const results=await Promise.all([api('summary'),api('trend'+suffix),api('movements'+suffix)])
        if(local!==revision)return
        body=overview(...results)
      }else{
        if(page==='orders')tools+=btn('charge','直接消费')+btn('open',icon('add')+'新建订单','primary')
        if(['accounts','lots'].includes(page))tools+=btn('grant',icon('add')+'发放积分','primary')
        const list=await api(page+suffix)
        if(local!==revision)return
        body=`<div class="panel"><form id="search" class="pad tools"><input aria-label="搜索" name="q" placeholder="会员 ID`+(page==='accounts'?'':' 或业务编号')+`（精确）" value="`+esc(query)+`"><button>查询</button>`+link('reset','重置')+'</form>'+records(list)+
         '<div class="pad row"><small>第 '+(offset/100+1)+' 页 · 本页 '+list.length+' 条</small><div class="tools">'+(offset?btn('prev','上一页'):'')+(list.length===100?btn('next','下一页'):'')+'</div></div></div>'
      }
    }
    if(local!==revision)return
    el.innerHTML='<div class="head"><div><h1>'+titles[page]+'</h1><p>'+details[page]+'</p></div><div class="tools">'+tools+'</div></div>'+body
    if($('#currency'))$('#currency').onchange=e=>{currency=e.target.value;go(page)}
    if($('#search'))$('#search').onsubmit=e=>{e.preventDefault();go(page,e.target.q.value.trim())}
  }catch(e){if(local===revision)el.innerHTML='<div class="panel empty">'+esc(e.message)+' '+link('refresh','重试')+'</div>'}
}

const field=(k,title,v='',type='text',extra='required')=>`<label>`+title+`<input name="`+k+`" value="`+esc(v)+`" type="`+type+`" `+extra+`></label>`
const select=(k,title,m,v)=>`<label>`+title+`<select name="`+k+`" required>`+opts(m,v)+'</select></label>'
const amount=(title='积分数量',v='',max=1000000000)=>field('amount',title,v,'number','required min="1" max="'+max+'"')
const note=()=>field('note','备注（选填）','','text','maxlength="150"')
function modal(title,html,submit,save){
  dialog.innerHTML='<div class="row"><h2 id="dialogTitle">'+esc(title)+'</h2>'+link('close',icon('close')+'关闭')+'</div><form>'+html+'<div role="alert" class="error"></div>'+(submit?'<div class="actions">'+btn('close','返回')+'<button class="primary" type="submit">'+submit+'</button></div>':'')+'</form>'
  if(!dialog.open)dialog.showModal()
  const form=$('dialog form')
  const nonce=uid()
  form.onsubmit=async e=>{
    e.preventDefault()
    if(!save)return
    const button=form.querySelector('[type=submit]')
    if(button.disabled)return
    button.disabled=true
    const data=Object.fromEntries(new FormData(form))
    form.querySelector('.error').textContent=''
    try{
      for(const f of form.querySelectorAll('[type=number][name]'))data[f.name]=Number(f.value)
      if('expires_at' in data){
        if(data.expires_at)data.expires_at=new Date(data.expires_at).toISOString()
        else delete data.expires_at
      }
      if('disabled' in data)data.disabled=data.disabled==='yes'
      if(await save(data,nonce))return
      dialog.close()
      await render()
    }catch(e){form.querySelector('.error').textContent=e.message}
    finally{button.disabled=false}
  }
}
function write(action,title,fields,patch={},submit='确认提交'){
  modal(title,fields,submit,async(data,nonce)=>{
    const r=await api(action,{...data,...patch},nonce)
    if(r.token){
      modal('密钥已生成','<p>仅展示一次，请立即保存到业务后端。</p><pre>'+esc(r.token)+'</pre>')
      render()
      return true
    }
    if(action==='currencies')currency=r.id
    notify(r.state==='pending'?'余额不足，订单待补足':r.account?'操作成功，当前可用 '+num(r.account.available)+' '+types()[r.currency]:'已保存')
  })
}
function orderView(o){
  const active=o.state==='open',pending=o.state==='pending'
  const details=[['会员',o.member],['积分类型',types()[o.currency]],['计价方式',modes[o.mode]+' · '+(o.plan?o.plan_name+' v'+o.version:'手动金额')],['扣减顺序',precedence(o.priority)],['预算 / 应扣 / 已退',[o.budget,o.due,o.refunded].map(num).join(' / ')],['未抵扣授信',num(o.credit)]]
  let html='<p>'+esc(o.id)+' '+statusTag(o.state)+'</p>'+details.map(([k,v])=>'<div class="line row">'+k+'<b>'+esc(v)+'</b></div>').join('')
  if(o.items.length)html+='<h3>用量明细</h3>'+tbl(['编号','项目','数量','单价（千分之一积分）'],o.items.map(i=>[esc(i.id),esc(i.metric),num(i.quantity),num(i.rate)]))
  const missing=(o.required||[]).filter(m=>!o.items.some(i=>i.metric===m))
  if(missing.length&&active)html+='<p>待登记必填项目 · '+missing.map(esc).join('、')+'</p>'
  html+='<h3>批次分摊</h3>'+tbl(['批次','来源','原始划入','当前占用或扣减','到期 (UTC)'],o.allocations.map(a=>[esc(a.lot_id),sources[a.source],num(a.original),num(a.amount),time(a.expires_at)]))
  html+='<div class="actions">'
  if(active||pending){
    html+=btn('cancel','取消订单','danger',o.id)
    if(active)html+=btn('increase','追加预算','',o.id)+(o.plan&&!o.fixed?btn('item','登记用量','',o.id):'')
    html+=btn('settle',pending?'重试结算':'结算','primary',o.id)
  }else if(['settled','partial'].includes(o.state))html+=btn('refund','办理退款','primary',o.id)
  modal('订单详情',html+'</div>')
}
function rateRow(metric='',rate=1000,required=false){
  return '<div class="rate"><input aria-label="项目编码" value="'+esc(metric)+'" placeholder="如 image" required><input aria-label="单价" type="number" value="'+rate+'" min="1" max="1000000000" required><label><input type="checkbox" '+(required?'checked':'')+'>必填</label>'+link('removeRate','移除')+'</div>'
}
function planForm(key){
  const p=plans.find(x=>x.code===key)
  const base=field('id','方案编码',key,'text',key?'readonly':'required')+field('name','方案名称',p?.name)+select('currency','积分类型',types(true),p?.currency||currency)+select('mode','扣减方式',modes,p?.mode)+select('pricing','定价方式',{flat:'固定积分',meter:'按项目用量'},p&&!p.fixed?'meter':'flat')
  modal(key?'发布新版本':'新增计价方案',base+'<div id="prices"></div>','发布方案',async data=>{
    if(data.pricing==='meter'){
      data.rates=Object.create(null)
      data.required=[]
      for(const r of document.querySelectorAll('.rate')){
        const [m,n,req]=r.querySelectorAll('input')
        const metric=m.value.trim()
        if(metric in data.rates)throw Error('项目编码重复')
        data.rates[metric]=Number(n.value)
        if(req.checked)data.required.push(metric)
      }
      if(!Object.keys(data.rates).length)throw Error('请至少设置一个计价项目')
    }
    delete data.pricing
    const r=await api('plans',data)
    notify('已发布 v'+r.version)
  })
  const kind=$('[name=pricing]')
  kind.onchange=()=>{
    const rates=p&&!p.fixed?p.rates:{text:2,image:4000}
    $('#prices').innerHTML=kind.value==='flat'?field('fixed','每次扣减积分',p?.fixed||10,'number','min="1" required'):
      '<div class="row"><h3>项目编码 · 单价（千分之一积分）</h3>'+link('addRate','新增项目')+'</div><div id="rates">'+
      Object.entries(rates).map(([m,r])=>rateRow(m,r,p?.required.includes(m))).join('')+
      '</div><p>例如 text 单价为 2 时，1,000 单位收取 2 积分。合计后向上取整。勾选的项目须在结算前登记。</p>'
  }
  kind.onchange()
}
async function act(a,k){
  switch(a){
    case 'nav':return go(k)
    case 'member':return go('movements',k)
    case 'refresh':return render()
    case 'reset':return go(page)
    case 'prev':offset-=100;return render()
    case 'next':offset+=100;return render()
    case 'close':return dialog.close()
    case 'adminEdit':return adminForm(k)
    case 'password':return modal('修改密码',passwordFields(),'确认修改',changePassword)
    case 'logout':await request('/admin/logout',{});return login()
    case 'newApp':return modal('新建应用',field('id','应用编码')+field('name','应用名称'),'创建',async d=>{await request('/admin/apps',d);dialog.close();await init(d.id);return true})
    case 'type':{
      const c=currencies.find(x=>x.code===k)
      const priorities=['gift,membership,purchase','gift,purchase,membership','membership,gift,purchase','membership,purchase,gift','purchase,membership,gift','purchase,gift,membership']
      return write('currencies',k?'编辑积分类型':'新增积分类型',field('id','类型编码',k,'text',k?'readonly':'required')+field('name','显示名称',c?.name)+select('priority','扣减顺序',Object.fromEntries(priorities.map(p=>[p,precedence(p)])),c?.priority)+field('credit_limit','每人后付授信（0 表示不允许欠款）',c?.credit_limit||0,'number','min="0" required')+select('disabled','状态',{no:'启用',yes:'停用'},c?.disabled?'yes':'no')+'<p>停用后可继续处理结算、退款、撤销和取消。</p>')
    }
    case 'plan':return planForm(k)
    case 'addRate':return $('#rates').insertAdjacentHTML('beforeend',rateRow())
    case 'quote':{
      const p=plans.find(x=>x.code===k)
      const inputs=Object.entries(p.rates).map(([key,rate],i)=>field('n'+i,esc(key)+' · '+num(rate/1000)+' 积分 / 单位',1,'number','required min="0" max="1000000000"')).join('')
      return modal('方案试算', '<p>'+esc(p.name)+' · v'+p.version+' · '+cname(p.currency)+'</p>'+(p.fixed?'<p>固定价 '+num(p.fixed)+'</p>':inputs)+'<h3 id="result"></h3>','试算',async d=>{
        const quantities=Object.fromEntries(Object.keys(p.rates).map((m,i)=>[m,d['n'+i]]).filter(([,n])=>n>0))
        const r=await api('quote?'+new URLSearchParams({plan:k,quantities:JSON.stringify(quantities)}))
        $('#result').textContent='应扣 '+num(r.amount)+' '+types()[r.currency]+' · v'+r.version
        return true
      })
    }
    case 'key':return write('keys','签发业务密钥',field('id','密钥编号')+field('name','用途')+select('scope','权限范围',scopes,'read'))
    case 'reverse':case 'revoke':return write(a,a==='reverse'?'撤销发放':'撤销密钥','<p>确认撤销 '+esc(k)+' ？此操作无法撤回。</p>'+(a==='reverse'?note():''),{id:k},'确认撤销')
    case 'grant':return write(a,labels[a],field('member','会员 ID',k)+select('currency','积分类型',types(true),currency)+select('source','来源',sources)+amount()+field('id','发放编号（充值请填写支付单号）','G-'+uid())+field('expires_at','过期时间（本地时间，留空为长期有效）','','datetime-local','')+note(),{},'确认发放')
    case 'open':case 'charge':{
      const choices=plans.filter(p=>p.currency===currency&&(a==='open'||p.fixed))
      const fields=field('member','会员 ID')+field('id','业务订单号','O-'+uid())+select('plan','计价方案 · '+cname(currency),{'':'手动指定',...Object.fromEntries(choices.map(p=>[p.code,p.name+' v'+p.version]))})+'<div id="manual"></div>'+note()
      modal(a==='open'?'新建订单':'直接消费',fields,a==='open'?'确认预留':'确认消费',async(d,nonce)=>{
        const p=choices.find(x=>x.code===d.plan)
        await api(a,{...d,currency,version:p?.version||0},nonce)
        notify('已提交 '+d.id)
      })
      const sel=$('[name=plan]')
      sel.required=false
      sel.onchange=()=>{
        const p=choices.find(x=>x.code===sel.value)
        $('#manual').innerHTML=(p?'<p>'+modes[p.mode]+'</p>':select('mode','扣减方式',modes))+(p?.fixed&&a==='charge'?'<p>扣减 '+num(p.fixed)+' 积分</p>':amount(a==='open'?'预留预算':'扣减积分',p?.fixed))
      }
      return sel.onchange()
    }
    case 'order':case 'refund':case 'settle':case 'cancel':case 'item':case 'increase':{
      const o=await api('order?id='+encodeURIComponent(k))
      if(a==='order')return orderView(o)
      let fields='<p>'+esc(o.member)+' · '+esc(o.id)+' · '+cname(o.currency)+'</p>'
      if(a==='refund')fields+=amount('退款积分',o.due-o.refunded,o.due-o.refunded)
      if(a==='increase')fields+=amount('追加积分')
      if(a==='settle')fields+=o.state==='pending'?'<p>待扣 '+num(o.due)+' 积分</p>':o.plan?'<p>按订单锁定价格结算 '+num(o.fixed||Math.ceil(o.items.reduce((n,i)=>n+i.quantity*i.rate,0)/1000))+' 积分</p>':amount('实际消费',o.budget)
      if(a==='cancel')fields+='<p>取消后将释放已占用的额度，过期积分将不可用。</p>'
      if(a==='item')fields+=field('id','用量编号','I-'+uid())+select('metric','计价项目',Object.fromEntries(Object.keys(o.rates).map(m=>[m,m])))+field('quantity','用量',1,'number','min="1" required')
      return write(a,labels[a],fields+note(),{order_id:k},'确认'+labels[a])
    }
  }
}
document.addEventListener('click',e=>{
  const b=e.target.closest('[data-act]')
  if(!b)return
  if(b.dataset.act==='removeRate')return b.closest('.rate').remove()
  act(b.dataset.act,b.dataset.key).catch(err=>{
    if(dialog.open)$('dialog .error').textContent=err.message
    else notify(err.message)
  })
})
init().catch(e=>{if(!$('.login')){login();notify(e.message)}})
