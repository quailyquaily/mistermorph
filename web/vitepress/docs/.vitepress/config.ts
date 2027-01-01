import { defineConfig } from 'vitepress'
import llmstxt, { copyOrDownloadAsMarkdownButtons } from 'vitepress-plugin-llms'
import { createThemeConfig, documentationSections } from './sidebar'

const editLinkPattern = 'https://github.com/quailyquaily/mistermorph/edit/master/web/vitepress/docs/:path'

export default defineConfig({
  title: 'Mister Morph',
  lang: 'en-US',
  description: 'Docs for usage, runtime, operations, and core embedding.',
  cleanUrls: true,
  ignoreDeadLinks: [/^\/schema\/[A-Za-z0-9_.-]+\.tsx$/],
  lastUpdated: true,
  appearance: false,
  head: [
    ['link', { rel: 'icon', href: '/favicon.ico', sizes: 'any' }],
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/favicon.svg' }],
    ['link', { rel: 'icon', type: 'image/png', sizes: '32x32', href: '/favicon-32x32.png' }],
    ['link', { rel: 'icon', type: 'image/png', sizes: '16x16', href: '/favicon-16x16.png' }],
    ['link', { rel: 'apple-touch-icon', sizes: '180x180', href: '/apple-touch-icon.png' }],
    ['link', { rel: 'mask-icon', href: '/safari-pinned-tab.svg', color: '#141414' }],
    ['link', { rel: 'manifest', href: '/site.webmanifest' }],
    ['meta', { name: 'theme-color', content: '#070707' }]
  ],
  markdown: {
    config(md) {
      md.use(copyOrDownloadAsMarkdownButtons)
    }
  },
  themeConfig: {
    ...createThemeConfig(editLinkPattern),
    logo: {
      src: '/mister-morph-logo.svg',
      alt: 'Mister Morph'
    },
    siteTitle: '',
    socialLinks: [
      { icon: 'github', link: 'https://github.com/quailyquaily/mistermorph' }
    ],
    search: {
      provider: 'local'
    },
    footer: {
      copyright: '© 2026 ARCH inc.'
    }
  },
  vite: {
    plugins: [
      llmstxt({
        excludeUnnecessaryFiles: false,
        sidebar: documentationSections,
        customTemplateVariables: {
          title: 'Mister Morph Docs',
          description: 'User guides, Runtime API, Go embedding, plugin contracts and skills.'
        }
      })
    ]
  }
})
