import { describe, expect, it } from 'vitest'
import type { ImportTree, Routing } from '../api/types'
import {
  displayImportSourceReference,
  mirrorMayCacheUpdates,
  summarizeImportTree,
  syncUnavailableReason,
  treeTraversalHeadline,
} from '../utils/routingSync'

const nestedTree: ImportTree = {
  ref: 'https://raw.githubusercontent.com/o/r/main/main.ini',
  kind: 'entry',
  source: 'url',
  hash: 'entry-hash',
  children: [
    { ref: 'https://raw.githubusercontent.com/o/r/main/layers/base.ini', kind: 'layer', source: 'url' },
    {
      ref: 'https://raw.githubusercontent.com/o/r/main/fragments/groups.txt',
      kind: 'fragment',
      source: 'url',
      children: [
        {
          ref: 'https://raw.githubusercontent.com/o/r/main/fragments/nested.txt',
          kind: 'fragment',
          source: 'url',
        },
      ],
    },
    {
      ref: 'local.ini',
      kind: 'document',
      source: 'file',
      children: [{ ref: 'bundle.ini', kind: 'document', source: 'zip' }],
    },
  ],
}

describe('routingSync 工具', () => {
  it('displayImportSourceReference 保留 scheme://host/path 并隐藏账号、查询参数与 fragment', () => {
    expect(
      displayImportSourceReference('https://raw.githubusercontent.com/o/r/main/main.ini'),
    ).toBe('https://raw.githubusercontent.com/o/r/main/main.ini')
    // 后端已脱敏的展示值保持不变（幂等）。
    expect(
      displayImportSourceReference(
        'https://raw.githubusercontent.com/o/r/main/main.ini?<redacted>',
      ),
    ).toBe('https://raw.githubusercontent.com/o/r/main/main.ini?<redacted>')
    expect(
      displayImportSourceReference(
        'https://user:pass@raw.example.test/o/r/main.ini?token=secret#frag',
      ),
    ).toBe('https://raw.example.test/o/r/main.ini?<redacted>')
    expect(
      displayImportSourceReference('HTTPS://RAW.Example.TEST/O/R/Main.INI'),
    ).toBe('https://raw.example.test/O/R/Main.INI')
    expect(displayImportSourceReference('https://raw.example.test/o/r/main.ini?')).toBe(
      'https://raw.example.test/o/r/main.ini',
    )
    expect(displayImportSourceReference('https://raw.example.test/o/r/main.ini?token=')).toBe(
      'https://raw.example.test/o/r/main.ini?<redacted>',
    )
    expect(displayImportSourceReference('https://raw.example.test/o/r/main.ini#?token=secret')).toBe(
      'https://raw.example.test/o/r/main.ini',
    )
    expect(displayImportSourceReference('http://127.0.0.1:8080/imports/main.ini')).toBe(
      'http://127.0.0.1:8080/imports/main.ini',
    )
    // 非 URL 引用（文件名、粘贴层标签）原样展示。
    expect(displayImportSourceReference('main.ini')).toBe('main.ini')
    expect(displayImportSourceReference('  override.ini  ')).toBe('override.ini')
    expect(displayImportSourceReference('')).toBe('')
    expect(displayImportSourceReference(undefined)).toBe('')
    // 无法解析的 HTTP(S) 文本不回落为可能含账号的文件名。
    expect(displayImportSourceReference('https://user:secret')).toBe('')
    expect(displayImportSourceReference('https://user:secret@')).toBe('')
    expect(displayImportSourceReference('https://raw.example.test:badport/main.ini')).toBe('')
  })

  it('summarizeImportTree 递归统计节点类型与 URL 拉取引用数', () => {
    expect(summarizeImportTree(nestedTree)).toEqual({
      total: 6,
      entry: 1,
      layer: 1,
      fragment: 2,
      document: 2,
      fetched: 4,
    })
  })

  it('summarizeImportTree 对缺失的树返回全 0', () => {
    expect(summarizeImportTree(undefined)).toEqual({
      total: 0,
      entry: 0,
      layer: 0,
      fragment: 0,
      document: 0,
      fetched: 0,
    })
  })

  it('treeTraversalHeadline 明确写出重新遍历的节点数', () => {
    expect(treeTraversalHeadline(summarizeImportTree(nestedTree))).toBe(
      '已重新遍历 6 个导入节点，上游内容与当前 routing 一致',
    )
    expect(treeTraversalHeadline(summarizeImportTree(undefined))).toBe(
      '已重新遍历导入树，上游内容与当前 routing 一致',
    )
  })

  it('mirrorMayCacheUpdates 只在镜像前缀启用且范围非空时提示', () => {
    expect(mirrorMayCacheUpdates(undefined)).toBe(false)
    expect(mirrorMayCacheUpdates({ github_mirror_prefix: '' })).toBe(false)
    expect(
      mirrorMayCacheUpdates({
        github_mirror_prefix: 'https://ghproxy.example/',
        github_mirror_targets: [],
      }),
    ).toBe(false)
    expect(
      mirrorMayCacheUpdates({
        github_mirror_prefix: 'https://ghproxy.example/',
        github_mirror_targets: ['raw.githubusercontent.com'],
      }),
    ).toBe(true)
    // 范围缺失按内置默认启用。
    expect(mirrorMayCacheUpdates({ github_mirror_prefix: 'https://ghproxy.example/' })).toBe(true)
  })

  it('syncUnavailableReason 区分原生、快照与可同步来源', () => {
    const base = { id: 'rt', refreshable: false } as Routing
    expect(syncUnavailableReason(base)).toBe('原生 routing 没有 INI 同步来源')
    expect(
      syncUnavailableReason({
        ...base,
        import_source: { refreshable: false, urls: [], layers: [], reason: 'uploaded files' },
      }),
    ).toBe('不可同步：uploaded files')
    expect(
      syncUnavailableReason({
        ...base,
        refreshable: true,
        import_source: { refreshable: true, urls: [], layers: [] },
      }),
    ).toBe('重新拉取保存的 INI 来源并查看 diff')
  })
})
