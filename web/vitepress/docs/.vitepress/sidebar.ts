// The site's sidebar and interface strings. The site is in English only.

const sidebar = [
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
      { text: 'Built-in Tools', link: '/guide/built-in-tools' },
      { text: 'Commands', link: '/guide/runtime-commands' },
      { text: 'Subagents', link: '/guide/subagents' },
      { text: 'MCP', link: '/guide/mcp' },
      { text: 'LLM Routing Policies', link: '/guide/llm-routing' }
    ]
  },
  {
    text: 'Developer',
    items: [
      { text: 'Create Your Own AI Agent', link: '/guide/build-your-own-agent' },
      { text: 'Create Your Own AI Agent: Advanced', link: '/guide/build-your-own-agent-advanced' },
      { text: 'Connect a Console to Your Program', link: '/guide/connect-console' },
      { text: 'Agent-Level Customization', link: '/guide/agent-level-customization' }
    ]
  },
  {
    text: 'References',
    items: [
      { text: 'Integration API', link: '/guide/integration-references' },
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

export function createThemeConfig(editLinkPattern: string) {
  return {
    nav: [
      { text: 'Home', link: '/' },
      { text: 'Overview', link: '/guide/overview' },
      { text: 'Developer', link: '/guide/build-your-own-agent' }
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
