---
title: Runtime API quickstart
description: Submit a task to Console over HTTP and follow it to completion.
---

# Runtime API quickstart

Start with a configured model in [Console](/guide/quickstart-cli). Set `MISTER_MORPH_SERVER_AUTH_TOKEN` before starting `morph console`. Use the same secret in the terminal running this example. [Authentication](./authentication) explains the base URL and token scope.

## Submit a task

This example uses Bash, curl and jq. It creates a new topic because the request omits `topic_id`.

```bash
base=http://127.0.0.1:9080/runtime
auth="Authorization: Bearer $MISTER_MORPH_SERVER_AUTH_TOKEN"
response=$(curl -fsS "$base/tasks" -H "$auth" -H 'Content-Type: application/json' \
  -d '{"task":"Suggest three names for a bookstore.","timeout":"2m"}')
task=$(jq -er '.id' <<<"$response")
topic=$(jq -er '.topic_id' <<<"$response")
```

## Read the result

HTTP 200 acknowledges submission. Poll the returned task ID or [subscribe over WebSocket](./websocket).

```bash
while result=$(curl -fsS "$base/tasks/$task" -H "$auth"); do
  case $(jq -r '.status' <<<"$result") in
    done) jq '.result.final.output' <<<"$result"; break ;;
    pending|failed|canceled) jq . <<<"$result"; break ;;
    queued|running) sleep 2 ;;
    *) jq . <<<"$result"; break ;;
  esac
done
```

A pending task needs an [approval](./api/approvals). If a response is lost, inspect recent tasks before retrying. A second submission can create another task.

## Continue the conversation

Send the same `topic_id` on the next request. With `think` enabled, Console applies its reasoning route to the literal prompt.

```bash
jq -n --arg topic "$topic" '{topic_id:$topic,think:true,task:"Compare those names."}' |
  curl -fsS "$base/tasks" -H "$auth" -H 'Content-Type: application/json' -d @-
```

[Task operations](./api/tasks) include compaction, child run inspection and workspace initialization. **Clearing a Console topic deletes finished messages.** Use compaction to reduce context while keeping history.

See the [HTTP reference](./api/) and the [runtime guide](https://github.com/quailyquaily/mistermorph/blob/master/docs/runtime-api.md) for pagination, steering and runtime-specific capabilities.
