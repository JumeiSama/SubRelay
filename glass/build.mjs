import { build } from 'esbuild'
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync, mkdirSync, cpSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

process.chdir(fileURLToPath(new URL('.', import.meta.url)))
const dest = process.argv[2] === 'desktop' ? '../backend/internal/web/dist' : 'dist'
if (dest === 'dist') cpSync('../website', dest, { recursive: true })
mkdirSync(dest + '/assets', { recursive: true })

// 只在生成的 HTML 中装入控件，普通服务器版不加载第二套 UI 依赖。
// 所有脚本和许可都随应用发布，离线运行不依赖第三方 CDN。
await build({
  entryPoints: ['src/controls.tsx'], outfile: dest + '/assets/relay.js',
  format: 'iife', globalName: 'SubRelayGlass', bundle: true, minify: true,
  target: 'safari16', define: { 'process.env.NODE_ENV': '"production"' }
})
// 直接用 Node 运行已锁定的 CLI，Windows 无需通过 shell 解析 .cmd 启动脚本。
execFileSync(process.execPath, ['node_modules/@tailwindcss/cli/dist/index.mjs',
  '-i', 'src/controls.css', '-o', dest + '/assets/relay.css', '--minify'
], { stdio: 'inherit' })
const licenses = ['LICENSE.liquid-glass', ...['react', 'react-dom', 'scheduler', '@ui-sdk/core', '@ui-sdk/react', 'tailwindcss'].map(pkg => 'node_modules/' + pkg + '/LICENSE')]
writeFileSync(dest + '/assets/licenses.txt', licenses.map(path => path + '\n' + readFileSync(path, 'utf8')).join('\n\n'))
const file = dest + '/index.html'
const html = readFileSync(file, 'utf8')
if (!html.includes('/assets/relay.js')) {
  writeFileSync(file, html.replace('</head>', '<link rel="stylesheet" href="/assets/relay.css">\n</head>')
    .replace('</body>', '<script src="/assets/relay.js"></script>\n</body>'))
}
