// The site's sidebar and interface strings. The site is in English only.

const guide = [
  {
    text: 'Getting Started',
    items: [
      { text: 'Overview', link: '/guide/overview' },
      { text: 'Quickstart (CLI)', link: '/guide/quickstart-cli' }
    ]
  },
  {
    text: 'Runtime',
    items: [
      { text: 'Runtime Modes', link: '/guide/runtime-modes' },
      { text: 'Prompt Architecture', link: '/guide/prompt-architecture' },
      { text: 'TODO and Heartbeat', link: '/guide/todo-and-heartbeat' },
      { text: 'Skills', link: '/guide/skills' },
      { text: 'Plugins', link: '/guide/plugins' },
      { text: 'Commands', link: '/guide/runtime-commands' },
      { text: 'Subagents', link: '/guide/subagents' },
      { text: 'MCP', link: '/guide/mcp' },
      { text: 'LLM Routing Policies', link: '/guide/llm-routing' }
    ]
  },
  {
    text: 'Reference',
    items: [
      { text: 'Built-in Tools', link: '/guide/built-in-tools' },
      { text: 'Config Fields', link: '/guide/config-reference' },
      { text: 'Filesystem Roots', link: '/guide/filesystem-roots' },
      { text: 'Environment Variables', link: '/guide/env-vars-reference' },
      { text: 'CLI Flags', link: '/guide/cli-flags' }
    ]
  },
  {
    text: 'Operations & Governance',
    items: [
      { text: 'Security and Guard', link: '/guide/security-and-guard' },
      { text: 'Config Patterns', link: '/guide/config-patterns' },
      { text: 'Repository Docs Map', link: '/guide/docs-map' }
    ]
  }
]

const developers = [
  {
    text: 'Developers',
    items: [
      { text: 'Overview', link: '/developers/' },
      { text: 'Schemas and downloads', link: '/developers/schemas' },
      { text: 'Examples', link: '/developers/examples' }
    ]
  },
  {
    text: 'Runtime API',
    items: [
      { text: 'Quickstart', link: '/developers/runtime/start' },
      { text: 'Authentication', link: '/developers/runtime/authentication' },
      { text: 'HTTP API reference', link: '/developers/runtime/api/' },
      { text: 'API data types', link: '/developers/runtime/api/types' },
      { text: 'WebSocket', link: '/developers/runtime/websocket' }
    ]
  },
  {
    text: 'Agent Development',
    items: [
      { text: 'Getting started', link: '/guide/build-your-own-agent' },
      { text: 'Embedding with Go', link: '/guide/build-your-own-agent-advanced' },
      { text: 'Custom tools', link: '/developers/agent/tools' },
      { text: 'Prompts and hooks', link: '/developers/agent/hooks' },
      { text: 'Custom LLM providers', link: '/developers/agent/providers' },
      { text: 'Agent engine', link: '/guide/agent-level-customization' },
      { text: 'Channel integration', link: '/developers/agent/channels' },
      { text: 'Connecting to Console', link: '/guide/connect-console' },
      { text: 'Go API reference', link: '/guide/integration-references' }
    ]
  },
  {
    text: 'Plugin Development',
    items: [
      { text: 'Getting started', link: '/developers/plugins/start' },
      { text: 'Manifest', link: '/developers/plugins/reference/manifest' },
      { text: 'Host API', link: '/developers/plugins/host' },
      { text: 'Hooks', link: '/developers/plugins/reference/hooks' },
      { text: 'Tools', link: '/developers/plugins/reference/tools' },
      { text: 'Services', link: '/developers/plugins/reference/services' },
      { text: 'Channels', link: '/developers/plugins/reference/channels' },
      { text: 'Memory', link: '/developers/plugins/reference/memory' },
      { text: 'Canvas', link: '/developers/plugins/reference/canvas' },
      { text: 'Orchestration', link: '/developers/plugins/reference/orchestration' },
      { text: 'Roles and jobs', link: '/developers/plugins/reference/roles' },
      { text: 'MCP servers', link: '/developers/plugins/reference/mcp' },
      { text: 'Lifecycle', link: '/developers/plugins/reference/lifecycle' },
      { text: 'Validation', link: '/developers/plugins/reference/validation' }
    ]
  },
  {
    text: 'Skill Development',
    items: [{ text: 'Writing a skill', link: '/developers/skills' }]
  }
]

export const documentationSections = [...guide, ...developers]

// Keep the published Go guide URLs while showing developer navigation on them.
const sidebar = {
  '/developers/': developers,
  ...Object.fromEntries(developers.flatMap(group => group.items)
    .filter(item => item.link.startsWith('/guide/')).map(item => [item.link, developers])),
  '/guide/': guide
}

export function createThemeConfig(editLinkPattern: string) {
  return {
    nav: [
      { text: 'Home', link: '/' },
      { text: 'Guide', link: '/guide/overview' },
      { text: 'Developers', link: '/developers/' },
      { text: 'Reference', link: '/guide/config-reference' }
    ],
    sidebar,
    docFooter: { prev: 'Previous', next: 'Next' },
    editLink: {
      pattern: editLinkPattern,
      text: 'Edit this page on GitHub'
    },
    outline: {
      level: [2, 3] as [number, number],
      label: 'On this page'
    }
  }
}
