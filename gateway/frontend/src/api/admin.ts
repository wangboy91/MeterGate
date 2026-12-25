export const errorLabels: Record<string, string> = {key_route_mismatch:'功能、别名与通道没有匹配的文本路由，请检查功能路由和通道授权',scope_required:'请选择功能、模型别名和通道',invalid_token_limits:'请核对过期时间、并发和预算',one_feature_required:'智能体必须绑定一个功能',key_daily_tokens:'已达到令牌今日用量上限',key_concurrency:'令牌并发已满',identity_mismatch:'用户或功能与授权不符',exchange_required:'此应用 Key 仅支持签发用户 JWT，请开启「使用用户 JWT」',exchange_denied:'此密钥未开启用户 JWT 签发',feature_denied:'此功能未启用或超出授权范围',text_only:'用户 JWT 和智能体仅支持文本调用',configuration_changed:'配置已被修改，请刷新后重试',invalid_login:'账号或密码错误',login_required:'请重新登录',password_change_required:'请先修改初始密码',platform_required:'需要平台管理员权限',application_denied:'无权访问该应用',candidate_denied:'模型不在当前别名或通道的候选范围',alias_model_kind:'模型类型必须与别名一致',alias_denied:'应用未获此别名授权',invalid_secret:'凭证格式无效',master_key_required:'服务器尚未配置凭证加密主密钥',invalid_supplier:'请填写有效 HTTPS 地址及供应商名称',invalid_path:'请填写有效的相对 API 路径',invalid_model:'请核对模型和适配协议',invalid_cost:'请核对成本与调用预算',invalid_app:'请核对应用名称、预算和并发',invalid_feature:'请核对功能预算和并发',feature_limit_exceeds_app:'功能并发不能超过应用并发',duplicate_key:'密钥已被其他应用使用',unknown_feature:'功能不存在',unknown_application:'应用不存在',password_length_10_72:'密码应为 10–72 字节',use_self_password:'请使用本人修改密码入口',id_conflict:'请求号已存在且参数不同',invalid_body:'请检查表单数据'}

export function createAdminApi(onUnauthorized: () => void) {
 return async function api(path:string,method='GET',body?:any,headers:Record<string,string>={}){
  const options:RequestInit={method,credentials:'same-origin',cache:'no-store',headers:{...headers}}
  if(body!==undefined){options.headers={...options.headers,'Content-Type':'application/json'};options.body=JSON.stringify(body)}
  const response=await fetch('/admin'+path,options)
  const payload=await response.json().catch(()=>({error:'unavailable'}))
  if(!response.ok){if(response.status===401&&path!=='/login'&&path!=='/password')onUnauthorized();throw new Error(errorLabels[payload.error]||payload.error||'请求失败')}
  return payload
}
}
