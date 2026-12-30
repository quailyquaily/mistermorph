const base=new URL(location.pathname.replace(/\/?$/,'/'),location.origin)
const deviceKey='morph-device:'+base.pathname
const alertsKey='morph-alerts:'+base.pathname
const manage=byId('manage'), notice=byId('notice'), endpointSelect=byId('endpoint')
const manifest=document.createElement('link')
manifest.rel='manifest'
manifest.href=new URL('api/pwa/manifest.webmanifest',base)
document.head.append(manifest)
if('serviceWorker' in navigator)navigator.serviceWorker.register(new URL('console_sw.js',base)).catch(()=>{})

function report(e){(manage.open?notice:statusLine).textContent=e.message}
function action(button,fn){
 button.onclick=async()=>{
  button.disabled=true
  try{await fn()}catch(e){report(e)}finally{button.disabled=false}
 }
}
function onSubmit(id,fn){
 const form=byId(id)
 form.onsubmit=async event=>{
  event.preventDefault()
  const submit=form.querySelector('button[type=submit]')
  submit.disabled=true
  notice.textContent=''
  try{await fn(form,form.querySelector('input'))}catch(e){report(e)}finally{submit.disabled=false}
 }
}
function entry(list,text,label,fn){
 const row=document.createElement('div'), name=document.createElement('span')
 row.className='entry'
 name.textContent=text
 row.append(name)
 if(label){
  const b=document.createElement('button')
  b.textContent=label
  action(b,fn)
  row.append(b)
 }
 list.append(row)
}

function cancelEdit(){
 if(editing)composer.querySelector('textarea').value=''
 editing=''
 byId('editing').hidden=true
 document.querySelector('[data-editing]')?.removeAttribute('data-editing')
}
byId('cancelEdit').onclick=cancelEdit
function editButton(user,id,text){
 const button=document.createElement('button')
 button.textContent='Edit'
 button.onclick=()=>{
  if(job)return
  const input=composer.querySelector('textarea')
  if(input.value&&!confirm('Replace your draft?'))return
  cancelEdit()
  editing=id
  user.dataset.editing='true'
  byId('editing').hidden=false
  input.value=text
  input.focus()
 }
 user.firstChild.append(button)
}
const tabs=manage.querySelectorAll('[data-tab]')
async function openTab(tab){
 notice.textContent=''
 for(const b of tabs){
  b.setAttribute('aria-current',String(b.dataset.tab===tab))
  byId(b.dataset.tab).hidden=b.dataset.tab!==tab
 }
 if(tab==='settings')await loadSettings()
 if(tab==='devices')await loadDevices()
 if(tab==='endpoints')await loadEndpoints()
 if(tab==='files'){
  if(destination!=='ep_console_local'){byId('files').hidden=true;throw Error('Select the local endpoint to manage files.')}
  const info=await api('workspace')
  byId('workspaceRoot').textContent=info.workspace_dir?'Root · '+info.workspace_dir:'Workspace disabled. Start Console with --dir.'
  byId('workspaceForm').querySelector('input').value=info.relative_dir||'.'
 }
 if(tab==='alerts'){
  byId('notify').textContent=localStorage.getItem(alertsKey)?'Disable notifications':'Enable notifications'
  const page=await api('notifications/events')
  byId('events').replaceChildren()
  for(const t of page.items)entry(byId('events'),t.status+' · '+t.task.slice(0,100))
 }
}
for(const b of tabs)action(b,()=>openTab(b.dataset.tab))
action(byId('manageButton'),()=>{manage.showModal();return openTab('settings')})
byId('dismiss').onclick=()=>manage.close()
manage.onclose=()=>{
 byId('fields').replaceChildren()
 byId('previewBox').replaceChildren()
 byId('endpointForm').reset()
 byId('trust').reset()
}
async function loadSettings(){
 const fields=byId('fields')
 fields.replaceChildren()
 const picker=byId('profile'), profile=picker.value
 const page=await api('settings/config'+(profile?'?profile='+encodeURIComponent(profile):''))
 if(picker.value!==profile)return
 picker.replaceChildren(new Option('Default',''))
 for(const name of page.profiles)picker.add(new Option(name,name))
 picker.value=profile
 for(const f of page.items){
  const label=document.createElement('label'), title=document.createElement('span')
  title.textContent=f.path
  const input=document.createElement(f.kind==='bool'?'select':'input')
  if(f.kind==='bool'){
   for(const item of ['','true','false'])input.add(new Option(item||'Default',item))
  }else{
   input.type=f.kind==='secret'?'password':f.kind==='number'?'number':'text'
   input.autocomplete='off'
   input.placeholder=f.kind==='secret'&&f.configured?'Saved · leave unchanged':'Default'
  }
  input.name=f.path
  input.value=f.value ?? ''
  input.dataset.initial=input.value
  input.dataset.kind=f.kind
  label.append(title,input)
  if(f.kind==='secret'&&f.configured){
   const clear=document.createElement('input')
   clear.type='checkbox'
   clear.onchange=()=>input.disabled=clear.checked
   label.append(clear,'Remove')
  }
  fields.append(label)
 }
}
byId('profile').onchange=()=>loadSettings().catch(report)
onSubmit('configEditor',async form=>{
 const changes={}
 for(const input of form.querySelectorAll('[data-kind]')){
  if(!input.disabled&&input.value===input.dataset.initial)continue
  const kind=input.dataset.kind
  changes[input.name]=input.disabled||!input.value?null:kind==='number'?Number(input.value):kind==='bool'?input.value==='true':input.value
 }
 if(!Object.keys(changes).length)return
 await api('settings/config',{profile:byId('profile').value,changes})
 await loadSettings()
 notice.textContent='Saved. Restart Console to apply changes.'
})
async function loadDevices(){
 const page=await api('auth/devices')
 const list=byId('deviceList')
 list.replaceChildren()
 byId('trust').hidden=page.items.some(d=>d.current)
 for(const d of page.items)entry(list,d.name+(d.current?' · This browser':'')+' · Expires '+new Date(d.expires_at*1000).toLocaleDateString(),'Revoke',async()=>{
  if(!confirm('Revoke '+d.name+' and sign out its active sessions?'))return
  await api('auth/devices/revoke',{id:d.id})
  if(d.current){await forgetDevice();location.reload()}
  else await loadDevices()
 })
}
onSubmit('trust',async(form,input)=>{
 const keys=await crypto.subtle.generateKey({name:'ECDSA',namedCurve:'P-256'},false,['sign','verify'])
 const publicKey=new Uint8Array(await crypto.subtle.exportKey('spki',keys.publicKey))
 const password=form.querySelector('input[type=password]')
 const request={name:input.value,password:password.value,public_key:btoa(String.fromCharCode(...publicKey))}
 password.value=''
 const {device_id,server_id}=await api('auth/devices/trust',request)
 await deviceStore('put',{device_id,server_id,key:keys.privateKey})
 localStorage.setItem(deviceKey,'trusted')
 form.reset()
 await loadDevices()
})
async function loadEndpoints(){
 const page=await api('endpoints')
 const list=byId('endpointList')
 list.replaceChildren()
 endpointSelect.replaceChildren()
 for(const e of page.items){
  endpointSelect.add(new Option(e.name,e.endpoint_ref))
  if(e.mode==='e2e')entry(list,e.name+' · '+e.url,'Remove',async()=>{
   await api('endpoints',{endpoint_ref:e.endpoint_ref,remove:true})
   await loadEndpoints()
  })
 }
 if(!page.items.some(e=>e.endpoint_ref===destination)){destination='ep_console_local';resetTopic('')}
 endpointSelect.value=destination
 byId('destination').hidden=page.items.length<2
}
endpointSelect.onchange=()=>{destination=endpointSelect.value;resetTopic('')}
onSubmit('endpointForm',async form=>{
 const {ref,url,code}=form.elements
 await api('endpoints',{endpoint_ref:ref.value,url:url.value,code:code.value})
 form.reset()
 await loadEndpoints()
})
onSubmit('workspaceForm',async(form,input)=>{
 await api('workspace',{path:input.value})
 byId('previewBox').replaceChildren()
 notice.textContent='Workspace changed.'
})
onSubmit('uploadForm',async(form,input)=>{
 const file=input.files[0]
 if(!file.size||file.size>760*1024)throw Error('Select a file between 1 byte and 760 KiB.')
 const data=await new Promise((resolve,reject)=>{
  const reader=new FileReader()
  reader.onload=()=>resolve(reader.result.split(',')[1])
  reader.onerror=()=>reject(reader.error)
  reader.readAsDataURL(file)
 })
 const result=await api('attachments',{path:file.name,data})
 const draft=composer.querySelector('textarea')
 draft.value+=(draft.value?'\n':'')+'Attached file: '+JSON.stringify(result.path)+'\n'
 byId('previewForm').querySelector('input').value=result.path
 form.reset()
 notice.textContent='Uploaded and added to draft.'
})
onSubmit('previewForm',async(form,input)=>{
 const box=byId('previewBox')
 box.replaceChildren()
 const result=await api('artifacts/preview',{path:input.value})
 const bytes=Uint8Array.from(atob(result.data),c=>c.charCodeAt(0))
 const image=/\.(png|jpeg|jpg|gif|webp)$/i.exec(result.path)
 if(image){
  const img=document.createElement('img')
  img.alt=result.path
  img.src='data:image/'+image[1].toLowerCase().replace(/^jpg$/,'jpeg')+';base64,'+result.data
  box.append(img)
 }else{
  const pre=document.createElement('pre')
  pre.textContent=new TextDecoder('utf-8',{fatal:true}).decode(bytes)
  box.append(pre)
 }
 const link=document.createElement('a')
 link.download=result.path.split('/').pop()
 link.href='data:application/octet-stream;base64,'+result.data
 link.textContent='Download · '+result.size+' bytes'
 box.append(link)
})

async function socketFor(task){
 const {ticket}=await api('stream/ticket',task?{task_id:task}:{})
 const url=new URL('api/'+(task?'stream':'notifications')+'/ws',base)
 url.protocol=url.protocol==='https:'?'wss:':'ws:'
 url.searchParams.set('ticket',ticket)
 return new WebSocket(url)
}
function taskStream(id){
 let socket,closed=false,latest,wake
 if(destination==='ep_console_local')socketFor(id).then(ws=>{
  if(closed){ws.close();return}
  socket=ws
  ws.onmessage=e=>{latest=JSON.parse(e.data);wake?.()}
  ws.onclose=()=>{socket=null;wake?.()}
 }).catch(()=>{})
 return {
  async next(){
   if(!latest)await new Promise(resolve=>{
    const timer=setTimeout(resolve,socket?2500:200)
    wake=()=>{clearTimeout(timer);resolve()}
   })
   wake=null
   if(latest){const value=latest;latest=null;return value}
   return api('tasks/'+encodeURIComponent(id))
  },
  close(){closed=true;socket?.close()}
 }
}
let notificationSocket,retry,previous=null
function startNotifications(){
 clearTimeout(retry)
 notificationSocket?.close()
 notificationSocket=null
 if(!localStorage.getItem(alertsKey)||!token||window.Notification?.permission!=='granted')return
 socketFor('').then(ws=>{
  notificationSocket=ws
  ws.onclose=()=>{if(ws===notificationSocket)retry=setTimeout(startNotifications,5000)}
  ws.onmessage=async e=>{
   const page=JSON.parse(e.data)
   const current=new Map()
   for(const t of page.items){
    current.set(t.id,t.status)
    if(!previous||previous.get(t.id)===t.status||!['pending','done','failed'].includes(t.status))continue
    const title=t.status==='pending'?'Approval requested':'Task '+t.status
    const options={body:'Morph · '+t.topic_id,tag:t.id}
    const registration=await navigator.serviceWorker?.getRegistration(base)
    if(registration)await registration.showNotification(title,options)
    else new Notification(title,options)
   }
   previous=current
  }
 }).catch(report)
}
action(byId('notify'),async()=>{
 if(localStorage.getItem(alertsKey))localStorage.removeItem(alertsKey)
 else{
  if(!window.Notification||await Notification.requestPermission()!=='granted')throw Error('Notifications unavailable or denied.')
  localStorage.setItem(alertsKey,'yes')
 }
 startNotifications()
 await openTab('alerts')
})
// Store a non-extractable CryptoKey. The localStorage marker only indicates
// that this browser opted in, and is never a login credential.
async function deviceStore(op,value){
 const db=await new Promise((resolve,reject)=>{
  const req=indexedDB.open('morph-console-keys',1)
  req.onupgradeneeded=()=>req.result.createObjectStore('devices')
  req.onsuccess=()=>resolve(req.result)
  req.onerror=()=>reject(req.error)
 })
 try{
  return await new Promise((resolve,reject)=>{
   const tx=db.transaction('devices',op==='get'?'readonly':'readwrite')
   const store=tx.objectStore('devices')
   const req=op==='put'?store.put(value,deviceKey):store[op](deviceKey)
   tx.oncomplete=()=>resolve(req.result)
   tx.onabort=()=>reject(tx.error)
  })
 }finally{db.close()}
}
async function forgetDevice(){
 if(!localStorage.getItem(deviceKey))return
 localStorage.removeItem(deviceKey)
 await deviceStore('delete').catch(report)
}
// Web Crypto returns fixed-width r and s. The Console protocol uses ASN.1 DER.
function derSignature(raw){
 function integer(bytes){
  let pos=0
  while(pos<bytes.length-1&&!bytes[pos])pos++
  const leading=bytes[pos]&128?[0]:[]
  return [2,bytes.length-pos+leading.length,...leading,...bytes.slice(pos)]
 }
 const pair=[...integer(raw.slice(0,32)),...integer(raw.slice(32))]
 return btoa(String.fromCharCode(48,pair.length,...pair))
}
async function trustedLogin(){
 const device=await deviceStore('get')
 if(!device)return
 const {device_id,server_id,key}=device
 const {challenge,server_id:issuer}=await api('auth/trust/challenge',{device_id})
 if(issuer!==server_id)throw Error('Console identity changed. Sign in with your password.')
 const text=['mistermorph-console-device-trust-v1',server_id,device_id,challenge].join('\n')
 const raw=await crypto.subtle.sign({name:'ECDSA',hash:'SHA-256'},key,new TextEncoder().encode(text))
 if(!token)await signIn('auth/trust/login',{device:{id:device_id},challenge,signature:derSignature(new Uint8Array(raw))})
}
api('auth/config').then(({password_required})=>{
 if(password_required===false)return signIn('auth/login',{})
 if(localStorage.getItem(deviceKey))return trustedLogin()
}).catch(report)
