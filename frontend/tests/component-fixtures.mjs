import { existsSync, readFileSync } from 'node:fs'
import ts from 'typescript'

const sourceRoot = new URL('../src/', import.meta.url)

export function compileComponent(file, { loadLocalDependencies = false } = {}) {
  const url = new URL(file, sourceRoot)
  const source = readFileSync(url, 'utf8')
  const { outputText } = ts.transpileModule(source, {
    fileName: url.pathname,
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
  })
  const evaluate = new Function('exports', 'require', outputText)
  return (imports) => {
    const exports = {}
    evaluate(exports, (name) => {
      if (name in imports) return imports[name]
      if (!loadLocalDependencies || (!name.startsWith('.') && !name.startsWith('@/'))) return {}

      const target = name.startsWith('@/') ? new URL(name.slice(2), sourceRoot) : new URL(name, url)
      const key = '@/' + target.pathname.slice(sourceRoot.pathname.length).replace(/\.ts$/, '')
      if (key in imports) return imports[key]
      if (target.pathname.endsWith('.json')) {
        return { default: JSON.parse(readFileSync(target, 'utf8')) }
      }
      const tsFile = target.pathname.endsWith('.ts') ? target : new URL(target.href + '.ts')
      return existsSync(tsFile) ? compileComponent(tsFile, { loadLocalDependencies })(imports) : {}
    })
    return exports
  }
}

export function findElement(node, match) {
  if (!node?.props) return
  if (match(node)) return node
  for (const child of [node.props.children].flat()) {
    const result = findElement(child, match)
    if (result) return result
  }
}
