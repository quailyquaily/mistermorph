---
title: Write your first plugin
description: Build a JavaScript tool, validate its manifest and call it from Morph.
---

# Write your first plugin

This example counts words in a string. It runs entirely in the embedded JavaScript runtime, with no network or storage access.

## Create the manifest

Create `wordcount/.morph-plugin/plugin.json`. The editor can use the `$schema` URL for completion.

```json
{
  "$schema": "https://docs.mistermorph.com/schema/morph-plugin.schema.json",
  "name": "wordcount",
  "version": "0.1.0",
  "tools": { "entry": "tools.js" }
}
```

## Implement the tool

Save this as `wordcount/tools.js` beside the `.morph-plugin` directory. The entry path is relative to the plugin root.

```js
export const tools = [{
  name: "count_words",
  description: "Count whitespace-separated words in text.",
  schema: {
    type: "object",
    properties: { text: { type: "string" } },
    required: ["text"],
    additionalProperties: false
  }
}]

export async function execute(host, req) {
  const text = req.args.text.trim()
  return { words: text ? text.split(/\s+/).length : 0 }
}
```

## Validate and try it

From the parent directory, check the manifest and referenced files. Validation runs without installing the plugin or executing its code.

```bash
morph plugins validate ./wordcount --json
morph plugins install ./wordcount
morph plugins enable wordcount
morph run 'Use plugin_wordcount__count_words to count the words in "one two three".'
```

The tool returns `{"words":3}`. The final command requires a configured model. Morph links a local plugin directory in place, so keep the folder where you installed it.

## Extend the example

Read the [tools contract](./reference/tools) to add arguments or on-demand loading. The [Host API](./host) provides settings and storage. For an end-to-end example, explore [Showcase](https://github.com/quailyquaily/mistermorph/tree/master/plugins/showcase).
