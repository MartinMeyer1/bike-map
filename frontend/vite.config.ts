import { createHash } from 'node:crypto'
import { readdirSync, readFileSync } from 'node:fs'
import { join, relative } from 'node:path'
import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'

/**
 * Builds the service worker (src/sw.ts) as /sw.js and writes into it every
 * file of the build and of public/, and a version that changes with any of
 * their contents, so a deploy replaces the cached app.
 */
function precache(): Plugin {
  const placeholder = '__PRECACHE__'
  return {
    name: 'precache',
    apply: 'build',
    enforce: 'post',
    buildStart() {
      this.emitFile({ type: 'chunk', id: 'src/sw.ts', fileName: 'sw.js' })
    },
    generateBundle(_, bundle) {
      const sw = bundle['sw.js']
      if (sw?.type !== 'chunk' || !sw.code.includes(placeholder)) {
        this.error('sw.js does not read __PRECACHE__')
      }
      const contents = new Map<string, string | Uint8Array>()
      for (const [name, item] of Object.entries(bundle)) {
        if (name !== 'sw.js' && !name.endsWith('.map')) {
          contents.set(name, item.type === 'chunk' ? item.code : item.source)
        }
      }
      for (const path of walk('public')) {
        contents.set(relative('public', path), readFileSync(path))
      }

      const hash = createHash('sha256')
      for (const [name, content] of [...contents].sort(([a], [b]) => a.localeCompare(b))) {
        hash.update(name).update(content)
      }
      // The backend redirects /index.html to /, and a navigation may not be
      // answered with a redirect: the shell is cached as /.
      const files = [...contents.keys()].map((name) =>
        name === 'index.html' ? '/' : '/' + name.split('/').map(encodeURIComponent).join('/'),
      )
      const manifest = { version: hash.digest('hex').slice(0, 16), files }
      sw.code = sw.code.replaceAll(placeholder, JSON.stringify(manifest))
    },
  }
}

function walk(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) =>
    entry.isDirectory() ? walk(join(dir, entry.name)) : [join(dir, entry.name)],
  )
}

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [react(), precache()],
  server: {
    port: 3000,
  },
})
