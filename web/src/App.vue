<script setup lang="ts">
import {ref} from 'vue'
import {ElTable,ElTableColumn,ElButton,ElInput,ElAlert} from 'element-plus'
const token=ref(''), app=ref(''), query=ref(''), error=ref(''), loading=ref(false)
const rows=ref<Record<string,unknown>[]>([])
async function load(){
  loading.value=true
  error.value=''
  rows.value=[]
  try{
    const params=new URLSearchParams({app:app.value,id:query.value})
    const res=await fetch('/internal/attempts?'+params,{headers:{Authorization:'Bearer '+token.value},cache:'no-store'})
    if(!res.ok)throw new Error('请核对审计凭证与应用编码')
    rows.value=await res.json()
  }catch(e){error.value=String(e)}finally{loading.value=false}
}
function clear(){token.value='';rows.value=[];error.value=''}
</script>
<template>
<header><b>MeterGate</b>　平台管理 <ElButton text :disabled="loading" @click="clear">清除会话</ElButton></header>
<main><h1>调用审计</h1>
<form @submit.prevent="load">
<ElInput v-model="token" type="password" placeholder="只读审计凭证" autocomplete="off" aria-label="审计凭证"/>
<ElInput v-model="app" placeholder="应用编码" aria-label="应用编码"/>
<ElInput v-model="query" placeholder="请求号或订单号" aria-label="请求号或订单号"/>
<ElButton type="primary" native-type="submit" :loading="loading">查询</ElButton>
</form>
<ElAlert v-if="error" :title="error" type="error" :closable="false"/>
<ElTable :data="rows" empty-text="暂无调用" stripe>
<ElTableColumn v-for="(name,key) in {id:'请求号',parent:'订单号',feature:'功能',state:'状态',provider:'连接',model:'实际模型',lane:'通道',status:'HTTP',units:'输入 / 输出',cost:'估算成本（微美元）'}" :key="key" :label="name" :prop="key" :min-width="key==='cost'?175:118" show-overflow-tooltip/>
</ElTable>
</main></template>
<style>
body{margin:0;background:#f4f7fb;color:#19304c;font:14px system-ui}
header{padding:18px 5%;background:white;border-bottom:1px solid #dde4ee}
header b{font-size:20px;color:#2455ae}
header button{float:right}
main{margin:42px auto;width:90%;max-width:1440px}
form{display:flex;gap:12px;margin:24px 0}
@media(max-width:680px){form{flex-direction:column}}
</style>
