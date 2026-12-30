// Only cache the signed-out shell. Never intercept API or artifact requests.
const scope=self.registration.scope
const cacheName='morph-shell-'+scope
self.addEventListener('install',event=>event.waitUntil((async()=>{
 const cache=await caches.open(cacheName)
 await cache.add(scope)
 await self.skipWaiting()
})()))
self.addEventListener('activate',event=>event.waitUntil(self.clients.claim()))
self.addEventListener('fetch',event=>{
 if(event.request.mode!=='navigate'||event.request.url!==scope)return
 event.respondWith((async()=>{
  const cache=await caches.open(cacheName)
  try{
   const response=await fetch(event.request)
   if(response.ok)await cache.put(scope,response.clone())
   return response
  }catch{return await cache.match(scope)||Response.error()}
 })())
})
self.addEventListener('notificationclick',event=>{
 event.notification.close()
 event.waitUntil((async()=>{
  const windows=await clients.matchAll({type:'window'})
  const app=windows.find(w=>w.url===scope)
  return app?app.focus():clients.openWindow(scope)
 })())
})
