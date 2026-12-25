export const uid = () => crypto.randomUUID()

export function createClient(currentApp, onUnauthorized) {
  async function request(path,body,key){
    const opt=body ? {method:'POST',headers:{'Content-Type':'application/json','Idempotency-Key':key||uid()},body:JSON.stringify(body)} : {}
    const res=await fetch(path,opt)
    const data=await res.json()
    if(!res.ok){
      if(res.status===401 && path!=='/admin/login') onUnauthorized()
      throw Error(data.error||'请求失败')
    }
    return data
  }
  const api=(action,body,key)=>request('/admin/apps/'+encodeURIComponent(currentApp())+'/'+action,body,key)
  return { request, api }
}
