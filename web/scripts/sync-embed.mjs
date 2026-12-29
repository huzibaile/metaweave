// 将 Vite 构建产物同步到 Go embed 目录（internal/adapter/httpapi/webui/dist）。
// 该目录随仓库提交，使 `go build` 不依赖 Node 也能产出带前端的单件二进制。
// 用法：npm run build:embed（先构建，再同步）。
import { cp, mkdir, readdir, rm } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

const webRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const src = path.join(webRoot, 'dist')
const dest = path.resolve(webRoot, '..', 'internal', 'adapter', 'httpapi', 'webui', 'dist')

try {
  await readdir(src)
} catch {
  console.error(`未找到构建产物目录：${src}。请先执行 npm run build。`)
  process.exit(1)
}

await rm(dest, { recursive: true, force: true })
await mkdir(dest, { recursive: true })
await cp(src, dest, { recursive: true })
const entries = await readdir(dest)
console.log(`已同步前端构建产物到 ${path.relative(webRoot, dest)}（${entries.length} 个条目）`)
