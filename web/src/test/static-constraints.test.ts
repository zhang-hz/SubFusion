import { readdirSync, readFileSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const srcDir = join(dirname(fileURLToPath(import.meta.url)), '..')

function walkFiles(dir: string, extension: string): string[] {
  const files: string[] = []
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const absolute = join(dir, entry.name)
    if (entry.isDirectory()) {
      files.push(...walkFiles(absolute, extension))
      continue
    }
    if (entry.name.endsWith(extension)) {
      files.push(absolute)
    }
  }
  return files
}

function listSourceFiles(dir: string): string[] {
  return walkFiles(dir, '.ts').concat(walkFiles(dir, '.tsx'))
}

function isTestFile(path: string): boolean {
  return path.endsWith('.test.ts') || path.endsWith('.test.tsx') || path.includes('/src/test/')
}

const sourceFiles = listSourceFiles(srcDir)
const productionFiles = sourceFiles.filter((path) => !isTestFile(path))

describe('AntD-only 静态约束', () => {
  it('只有入口 import 官方 antd/dist/reset.css，不存在自研 CSS 文件', () => {
    const cssImports: string[] = []
    const cssFiles = walkFiles(srcDir, '.css')
    for (const file of sourceFiles) {
      const content = readFileSync(file, 'utf8')
      const matches = content.matchAll(/(?:import\s+['"]|from\s+['"])([^'"]+\.css)['"]/g)
      for (const match of matches) {
        cssImports.push(`${relative(srcDir, file)} -> ${match[1]}`)
      }
    }
    expect(cssFiles).toHaveLength(0)
    expect(cssImports).toEqual(['main.tsx -> antd/dist/reset.css'])
  })

  it('生产代码不写内联 style 属性', () => {
    const violations: string[] = []
    for (const file of productionFiles) {
      const content = readFileSync(file, 'utf8')
      if (/\bstyle=\{/.test(content)) {
        violations.push(relative(srcDir, file))
      }
    }
    expect(violations).toEqual([])
  })

  it('不引入 ProComponents、Tailwind、拖拽库、CSS-in-JS 库或自绘组件库', () => {
    const forbidden =
      /from\s+['"](@ant-design\/pro-[^'"]+|@dnd-kit\/[^'"]+|[^'"]*tailwind[^'"]*|styled-components|@emotion\/[^'"]+|[^'"]*react-dnd[^'"]*|react-beautiful-dnd|sortablejs)['"]/
    const violations: string[] = []
    for (const file of productionFiles) {
      const content = readFileSync(file, 'utf8')
      if (forbidden.test(content)) {
        violations.push(relative(srcDir, file))
      }
    }
    expect(violations).toEqual([])
  })

  it('不手写重复 DTO：业务类型来自生成的 OpenAPI schema', () => {
    const typesFile = readFileSync(join(srcDir, 'api', 'types.ts'), 'utf8')
    expect(typesFile).toContain("from './schema'")
    expect(typesFile).toContain("type Schemas = components['schemas']")
  })

  it('不使用 dangerouslySetInnerHTML', () => {
    const violations: string[] = []
    for (const file of productionFiles) {
      const content = readFileSync(file, 'utf8')
      if (content.includes('dangerouslySetInnerHTML')) {
        violations.push(relative(srcDir, file))
      }
    }
    expect(violations).toEqual([])
  })

  it('不再引用 Drawer（创建与预览浮层统一使用 AntD Modal）', () => {
    const violations: string[] = []
    for (const file of productionFiles) {
      const content = readFileSync(file, 'utf8')
      if (/\bDrawer\b/.test(content)) {
        violations.push(relative(srcDir, file))
      }
    }
    expect(violations).toEqual([])
  })
})
