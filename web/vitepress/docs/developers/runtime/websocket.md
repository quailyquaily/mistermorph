---
title: WebSocket snapshots
description: Subscribe to one Console task and recover from interruptions.
---

# WebSocket snapshots

Use the ID from [task submission](./start). Connect to `/runtime/stream/ws?task_id=<id>` with the runtime bearer header. Use `wss://` with HTTPS. When sending an Origin header, match the request host.

## Subscribe from a backend

This example uses Node.js and the `ws` package. Supply `MORPH_TASK_ID` and `MISTER_MORPH_SERVER_AUTH_TOKEN` in the environment.

```js
import WebSocket from 'ws'

const base = new URL('http://127.0.0.1:9080/runtime/')
const id = process.env.MORPH_TASK_ID
const headers = { Authorization: 'Bearer ' + process.env.MISTER_MORPH_SERVER_AUTH_TOKEN }
const url = new URL('stream/ws', base)
url.protocol = base.protocol === 'https:' ? 'wss:' : 'ws:'
url.searchParams.set('task_id', id)
const socket = new WebSocket(url, { headers })
socket.on('message', data => {
  const frame = JSON.parse(data.toString())
  console.log(frame.status)
  if (['done', 'failed', 'canceled'].includes(frame.status)) socket.close()
})
socket.on('error', error => console.error(error.message))
socket.on('close', async () => {
  const response = await fetch(new URL('tasks/' + encodeURIComponent(id), base), { headers })
  if (response.ok) console.log(await response.json())
  else console.error(response.status)
})
```

## Reconnect safely

Each frame represents a snapshot. Replace the preview when a newer snapshot arrives. Appending every frame can duplicate text. After a disconnect, read `GET /tasks/{task_id}`. If the task is still active, reconnect to the same ID. The stored task holds the final result.

Browser WebSocket clients cannot set the bearer header. Use a trusted backend or the Console's own session flow.

[Streaming endpoint](./api/streaming) · [Frame schema](./api/types#streamframe)
