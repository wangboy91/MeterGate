'use strict'

const $ = id => document.getElementById(id)
const steps = ['会员支付','充值到账','首充赠送','第一单 · 预留','调用文案模型',
               '按量结算','第二单 · 预留','模拟模型拒绝','释放预留','核对积分账目']
const num = n => n.toLocaleString('en-US', {maximumFractionDigits: 3})
const esc = s => String(s).replace(/[&<>"']/g, c =>
  ({'&':'&amp;', '<':'&lt;', '>':'&gt;', '"':'&quot;', "'":'&#39;'}[c]))
let report = {phase:'idle'}
let timer

function pill(id, text, style='') {
  $(id).textContent = text
  $(id).className = 'pill ' + style
}

function render() {
  const r = report
  const running = r.phase === 'running'
  const done = r.phase === 'done'
  const events = r.events || []
  $('run').disabled = running
  $('run').querySelector('span').textContent = running ? '正在运行…' : r.phase==='review' && r.model_steps ? '核对原订单' : r.id ? '换新会员再跑一遍' : '运行完整流程'
  $('error').hidden = !r.error
  $('error').textContent = r.error || ''
  $('member').textContent = r.member || '新会员'
  for(const k of ['available','frozen']) $(k).textContent = num(r.account?.[k] || 0)
  $('spent').textContent = num(r.spent || 0)
  $('summary').textContent = done ?
    r.lots.map(l => (l.source==='gift'?'赠送':'充值')+'剩余 '+l.remaining+' 分').join('　·　') :
    '首充 10 元得 100 分，额外赠送 20 分。'
  pill('phase', done ? '已对平 · 10 / 10' : running ? '运行中 · '+events.length+' / 10' :
       r.phase==='cancelled' ? '已取消' : r.error ? '待核对' : '准备就绪', done ? 'ok' : r.error ? 'wait' : '')
  pill('first', r.spent ? '已结算' : r.output ? '已生成' : '待生成', r.spent ? 'ok' : '')
  $('copy').textContent = r.output || '模型返回的文案会展示在这里。'
  let calc = '预留 60 分，按实际输入和输出 Token 结算。'
  if (r.orders?.[0]?.state === 'settled') {
    const o = r.orders[0]
    const line = (l,v) => '<div class="row"><span>'+esc(l)+'</span><strong>'+esc(v)+'</strong></div>'
    calc = o.items.map(i => line((i.metric==='input'?'输入':'输出')+' '+num(i.quantity)+' Token × '+
      num(i.rate/1000), num(i.rate*i.quantity/1000)+' 分')).join('')
    calc += line(o.allocations.map(a => (a.source==='gift'?'赠送':'充值')+' '+a.amount).join(' + '),
                 '实扣 '+o.due+' 分')
  }
  $('calc').innerHTML = calc
  $('failed').innerHTML = r.released && r.phase!=='cancelled' ?
    '<div class="row"><h2>第二单 · 模型拒绝</h2><span class="pill ok">已退回 '+num(r.released)+' 分</span></div>'+
    '<p>失败单已取消，预留全部释放，本单未扣积分。</p>' : ''
  $('events').innerHTML = steps.map((label,i) => {
    const e = events[i]
    const cls = e ? e.kind+' '+e.status : ''
    return '<button class="event '+cls+'" data-index="'+i+'" '+(e?'':'disabled')+'>'+
      '<div><em>'+String(i+1).padStart(2,'0')+'</em><span><strong>'+esc(e?.title||label)+
      '</strong><small>'+esc(e?.detail || (running && i===events.length?'处理中…':'等待执行'))+
      '</small></span></div><b>'+(e?num(e.available):'—')+'</b><span>'+(e?num(e.frozen):'—')+
      '</span><i>'+(e?'›':'')+'</i></button>'
  }).join('')
}

const json = obj => '<pre>'+esc(JSON.stringify(obj,null,2))+'</pre>'
function inspect(index) {
  const e = report.events[index]
  $('traceTitle').textContent = e.title
  const calls = report.traces.slice(e.start, e.end)
  $('trace').innerHTML = '<p>'+esc(e.detail)+'　·　可用 '+e.available+'　冻结 '+e.frozen+'</p>'+
    (index === 0 ? '<strong>模拟支付回执</strong>'+json(report.payment_receipt) : '')+
    calls.map((t,i) => '<details '+(i===0?'open':'')+'><summary><strong>'+esc(t.service)+
      '</strong>'+esc(t.method+' '+t.path)+'　HTTP '+t.status+' · '+t.ms+' ms</summary>'+
      '<h4>请求 · 已省略凭据</h4>'+json({headers:t.headers,body:t.body})+
      '<h4>响应</h4>'+json(t.response)+'</details>').join('')
  $('trace').parentElement.showModal()
  $('trace').parentElement.scrollTop = 0
}

async function update(start=false) {
  clearTimeout(timer)
  if (start) $('run').disabled = true
  try {
    const res = start ? await fetch('/api/run', {
      method:'POST', headers:{'X-Demo':'copyshop','If-Run':report.id||''}
    }) : await fetch('/api/current')
    if (!res.ok) throw new Error('业务服务返回 HTTP '+res.status)
    const next = await res.json()
    const changed = start || report.id!==next.id || report.phase!==next.phase ||
      report.events?.length!==next.events?.length || $('run').disabled && next.phase!=='running'
    report = next
    if(changed) render()
    if(report.phase==='running') timer=setTimeout(()=>update(),300)
  } catch(err) {
    $('error').hidden=false
    $('error').textContent='暂时无法查询结果，将重新读取本轮状态。'+err.message
    $('run').disabled=true
    timer=setTimeout(()=>update(),2000)
  }
}

$('events').onclick = event => {
  const target = event.target.closest('button')
  if(target) inspect(Number(target.dataset.index))
}
$('close').onclick = () => $('trace').parentElement.close()
$('run').onclick = () => update(true)
update()
