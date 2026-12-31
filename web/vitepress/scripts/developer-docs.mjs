import { copyFileSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import yaml from 'js-yaml'

const root = resolve(import.meta.dirname, '../../..')
const docs = resolve(root, 'web/vitepress/docs')
const repo = 'https://github.com/quailyquaily/mistermorph/blob/master'
const read = path => readFileSync(resolve(root, path), 'utf8')
const page = (path, title, description, body) => {
  writeFileSync(resolve(docs, 'developers', path + '.md'),
    `---\ntitle: ${JSON.stringify(title)}\ndescription: ${JSON.stringify(description)}\neditLink: false\n---\n\n# ${title}\n\n${body.trim()}\n`)
}
for (const dir of ['public/openapi', 'public/schema', 'developers/runtime/api', 'developers/plugins/reference']) {
  mkdirSync(resolve(docs, dir), { recursive: true })
}

const files = readdirSync(resolve(root, 'assets/schema')).sort().map(name => {
  const path = '/schema/' + name
  copyFileSync(resolve(root, 'assets/schema', name), docs + '/public' + path)
  const kind = name.endsWith('.d.ts') ? 'TypeScript' : name.endsWith('.schema.json') ? 'JSON Schema' : 'Example'
  return { name, kind, path }
})
const openapi = { control: '/openapi/control.yaml', full: '/openapi/full.yaml' }
writeFileSync(docs + '/public/schema/index.json', JSON.stringify({ openapi, files }, null, 2) + '\n')
page('schemas', 'Schemas and downloads', 'Use these files in an editor, a client generator or a plugin project.', [
  'Download the [machine-readable index](/schema/index.json). Paths in the index are relative to the origin. These URLs track the current documentation build.',
  '## Runtime API',
  '[Control OpenAPI](/openapi/control.yaml) covers task clients. [Full OpenAPI](/openapi/full.yaml) adds management operations. [Browse operations](/developers/runtime/api/).',
  ...['JSON Schema', 'TypeScript', 'Example'].flatMap(kind => [
    '## ' + kind + ' files',
    files.filter(f => f.kind === kind).map(f => `- [${f.name}](${f.path})`).join('\n')
  ]),
  '## Tool parameters',
  'The Console exposes built-in and channel tool schemas at `GET /api/settings/tools/schemas` with a Console session. The runtime bearer token only applies to the separate `/runtime` API.'
].join('\n\n'))

// Keep the reference in sync with the two specifications. Preserve exact request
// and response shapes, including inline schemas, for generated client authors.
const specs = {}
for (const [name, path] of Object.entries(openapi)) {
  const source = 'docs/runtime-api.' + name + '.openapi.yaml'
  copyFileSync(resolve(root, source), docs + '/public' + path)
  specs[name] = yaml.safeLoad(read(source))
}
const groups = new Map()
const code = (value, format = 'yaml') => '\n\n```' + format + '\n' + yaml.safeDump(value, { lineWidth: 96 }) + '```\n'
const clean = value => value.replace(/\s+/g, ' ').replaceAll('<', '&lt;').replaceAll('{{', '&#123;&#123;').replaceAll('|', '&#124;')
for (const [path, methods] of Object.entries(specs.full.paths)) {
  for (const [method, op] of Object.entries(methods)) {
    if (!op.operationId) continue
    const tag = op.tags[0]
    if (!groups.has(tag)) groups.set(tag, [])
    const scope = specs.control.paths[path]?.[method] ? 'Control + Full' : 'Full'
    const { operationId, tags, summary, description, ...contract } = op
    const name = method.toUpperCase() + ' ' + path
    const refs = [...new Set(JSON.stringify(contract).match(/#\/components\/schemas\/[\w.-]+/g) || [])]
    const links = refs.map(ref => ref.split('/').pop()).map(key => `[${key}](./types#${key.toLowerCase()})`)
    const params = op.parameters?.map(({ name, in: location, required, schema, description }) => {
      const type = schema.type || schema.$ref.split('/').pop()
      return `| \`${name}\` | ${location} | ${type} | ${required ? 'Yes' : 'No'} | ${clean(description || '')} |`
    })
    const responses = Object.entries(op.responses).map(([status, res]) => {
      const response = res.$ref ? specs.full.components.responses[res.$ref.split('/').pop()] : res
      return `- \`${status}\` ${clean(response.description)}`
    })
    const body = [`## \`${name}\` {#${operationId}}`, `**${clean(summary)}** · ${scope}`,
      description && clean(description),
      params?.length && '| Parameter | In | Type | Required | Description |\n|---|---|---|---|---|\n' + params.join('\n'),
      op.requestBody && '**Request body** · ' + Object.keys(op.requestBody.content).join(', '),
      '**Responses**\n\n' + responses.join('\n'),
      links.length && 'Types · ' + links.join(' · '),
      '<details>\n<summary>OpenAPI definition</summary>' + code(contract) + '\n</details>']
    groups.get(tag).push({ name, operationId, scope, summary, body: body.filter(Boolean).join('\n\n') })
  }
}
const index = ['[Control YAML](/openapi/control.yaml) · [Full YAML](/openapi/full.yaml) · [Data types](./types)',
  'Append these paths to the runtime base URL, usually `/runtime`. [Set up authentication](/developers/runtime/authentication) before calling protected endpoints. Availability depends on the runtime.']
for (const [tag, ops] of groups) {
  const slug = tag.toLowerCase()
  index.push(`## [${tag}](./${slug})`, '| Operation | Scope | Purpose |\n|---|---|---|\n' +
    ops.map(op => `| [\`${op.name}\`](./${slug}#${op.operationId}) | ${op.scope} | ${clean(op.summary)} |`).join('\n'))
  page('runtime/api/' + slug, tag + ' API', 'Runtime HTTP operations and their OpenAPI definitions.',
    ['[All operations](/developers/runtime/api/) · [Data types](./types) · [Full OpenAPI](/openapi/full.yaml)', ...ops.map(op => op.body)].join('\n\n'))
}
page('runtime/api/index', 'HTTP API reference', 'Find an operation by resource, HTTP method or path.',
  index.join('\n\n').replaceAll('](./', '](/developers/runtime/api/'))
page('runtime/api/types', 'API data types', 'Request bodies, responses and nested types from the Full specification.',
  Object.entries(specs.full.components.schemas).sort(([a],[b]) => a.localeCompare(b))
    .map(([key, schema]) => `## ${key} {#${key.toLowerCase()}}` + code(schema, 'text')).join('\n'))

// Use the repository plugin manual as the source for the module contracts.
const manual = read('docs/plugins.md')
const sections = [
  ['manifest', 'Manifest', '## What is read from a plugin'],
  ['mcp', 'MCP servers', '### MCP servers'],
  ['memory', 'Memory', '### A plugin that keeps the memories'],
  ['tools', 'Tools', '### JavaScript tools'],
  ['services', 'Services', '### Background JavaScript service'],
  ['roles', 'Roles and jobs', '### Roles from agent files'],
  ['channels', 'Channels', '### JavaScript channel plugins'],
  ['validation', 'Validation', '### Checking a plugin'],
  ['canvas', 'Canvas', '### A page in the Console'],
  ['lifecycle', 'Plugin lifecycle', '## How a conversation uses a plugin'],
  ['hooks', 'Hooks', '## Hooks'],
  ['orchestration', 'Orchestration', '## Multi-topic orchestration'],
  [null, null, '## An agent on another machine']
]
const positions = sections.map(([, , heading]) => {
  const i = manual.indexOf('\n' + heading + '\n')
  if (i < 0) throw Error('Missing docs/plugins.md section ' + heading)
  return i + 1
})
for (const [i, [slug, title, heading]] of sections.slice(0, -1).entries()) {
  if (positions[i + 1] <= positions[i]) throw Error('Check section order in docs/plugins.md')
  const body = manual.slice(positions[i] + heading.length, positions[i + 1])
    .replace(/^###(#*) /gm, '##$1 ')
    .replaceAll('](../assets/schema/', '](/schema/')
    .replaceAll('](../', '](' + repo + '/')
    .replace(/\]\((arch|console)\//g, '](' + repo + '/docs/$1/')
    .replaceAll('](./', '](' + repo + '/docs/')
    .replaceAll('](#', '](' + repo + '/docs/plugins.md#')
    .replaceAll('https://raw.githubusercontent.com/quailyquaily/mistermorph/master/assets/schema/', 'https://docs.mistermorph.com/schema/')
  page('plugins/reference/' + slug, title, 'Plugin development reference.',
    `[Plugin quickstart](/developers/plugins/start) · [Schemas](/developers/schemas) · [Source](${repo}/docs/plugins.md)\n\n${body}`)
}
