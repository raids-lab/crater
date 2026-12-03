import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as jsx from 'react/jsx-runtime'
import ts from 'typescript'
import { z } from 'zod'

const source = readFileSync(
  new URL('../src/components/file/data-update-form.tsx', import.meta.url),
  'utf8'
)
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
})

function findElement(node, match) {
  if (!node?.props) return
  if (match(node)) return node
  for (const child of [node.props.children].flat()) {
    const result = findElement(child, match)
    if (result) return result
  }
}

function mountEditor(loadValues) {
  const hooks = []
  const resets = []
  const errors = []
  const writes = []
  let hookIndex = 0
  const imports = {
    'react/jsx-runtime': jsx,
    zod: { z },
    react: {
      useState: (initial) => {
        const state = (hooks[hookIndex++] ??= { value: initial })
        return [state.value, (value) => (state.value = value)]
      },
      useRef: (initial) => (hooks[hookIndex++] ??= { current: initial }),
      useEffect: (effect) => {
        hooks[hookIndex++] ??= { cleanup: effect() }
      },
    },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    'react-hook-form': {
      useForm: () => ({
        reset: (values) => resets.push(values),
        handleSubmit: (submit) => submit,
      }),
    },
    '@hookform/resolvers/zod': { zodResolver: () => () => {} },
    '@tanstack/react-query': {
      useQueryClient: () => ({}),
      useMutation: () => ({ mutate: (values) => writes.push(values), isPending: false }),
    },
    '@/components/file/data-create-form': { dataFormSchema: z.object({}) },
    sonner: { toast: { error: (error) => errors.push(error) } },
    '@/utils/toast': { showErrorToast: (error) => errors.push(error) },
  }
  const exports = {}
  new Function('exports', 'require', outputText)(exports, (name) => imports[name] ?? {})
  return {
    render: () => {
      hookIndex = 0
      return exports.DatasetUpdateForm({ datasetId: 7, loadValues })
    },
    unmount: () => {
      for (const hook of hooks) hook.cleanup?.()
    },
    resets,
    errors,
    writes,
  }
}

test('edit claims the dialog while loading and a cancelled read cannot reopen it', async () => {
  const read = Promise.withResolvers()
  const editor = mountEditor(() => read.promise)
  const opening = editor.render().props.onOpenChange(true)

  const loading = editor.render()
  assert.equal(loading.props.open, true)
  assert.ok(findElement(loading, (node) => node.props.role === 'status'))
  const form = findElement(loading, (node) => node.type === 'form')
  assert.equal(form.props.hidden, true)
  await form.props.onSubmit({ datasetName: 'Incomplete' })
  assert.deepEqual(editor.writes, [])

  findElement(loading, (node) => node.props.children === 'common.cancel').props.onClick()
  assert.equal(editor.render().props.open, false)
  read.resolve({ datasetName: 'Late dataset' })
  await opening
  assert.equal(editor.render().props.open, false)
  assert.deepEqual(editor.resets, [])
  assert.deepEqual(editor.errors, [])
})

test('a superseded error cannot close the reopened editor or show a toast', async () => {
  const oldRead = Promise.withResolvers()
  const currentRead = Promise.withResolvers()
  const reads = [oldRead, currentRead]
  const editor = mountEditor(() => reads.shift().promise)
  const firstOpening = editor.render().props.onOpenChange(true)
  await editor.render().props.onOpenChange(false)
  const currentOpening = editor.render().props.onOpenChange(true)

  oldRead.reject(new Error('Cancelled read failed'))
  await firstOpening
  assert.deepEqual(editor.errors, [])
  assert.equal(editor.render().props.open, true)
  assert.ok(findElement(editor.render(), (node) => node.props.role === 'status'))

  const values = { datasetName: 'Fresh dataset' }
  currentRead.resolve(values)
  await currentOpening
  const ready = editor.render()
  assert.equal(ready.props.open, true)
  assert.equal(
    findElement(ready, (node) => node.props.role === 'status'),
    undefined
  )
  const form = findElement(ready, (node) => node.type === 'form')
  assert.equal(form.props.hidden, false)
  await form.props.onSubmit(values)
  assert.deepEqual(editor.resets, [values])
  assert.deepEqual(editor.writes, [values])
})

test('current failures close the loader and still allow retry', async () => {
  const failure = new Error('Current read failed')
  const values = { datasetName: 'Recovered dataset' }
  const reads = [
    () => Promise.reject(failure),
    () => Promise.resolve(),
    () => Promise.resolve(values),
  ]
  const editor = mountEditor(() => reads.shift()())

  await editor.render().props.onOpenChange(true)
  assert.equal(editor.render().props.open, false)
  await editor.render().props.onOpenChange(true)
  assert.equal(editor.render().props.open, false)
  assert.deepEqual(editor.errors, [failure, 'dataset.toast.detailUnavailable'])

  await editor.render().props.onOpenChange(true)
  assert.equal(editor.render().props.open, true)
  assert.deepEqual(editor.resets, [values])
})

test('an unmounted editor ignores late read errors', async () => {
  const read = Promise.withResolvers()
  const editor = mountEditor(() => read.promise)
  const opening = editor.render().props.onOpenChange(true)
  editor.unmount()
  read.reject(new Error('Read failed after navigation'))
  await opening
  assert.deepEqual(editor.resets, [])
  assert.deepEqual(editor.errors, [])
})
