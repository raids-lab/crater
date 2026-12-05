import { zodResolver } from '@hookform/resolvers/zod'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { flushSync } from 'react-dom'
import { createRoot } from 'react-dom/client'
import { Controller, createFormControl } from 'react-hook-form'
import * as jsx from 'react/jsx-runtime'
import ts from 'typescript'
import { z } from 'zod'

function loadComponent(file, imports) {
  const source = readFileSync(new URL('../src/components/file/' + file, import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
  })
  const exports = {}
  new Function('exports', 'require', outputText)(exports, (name) => imports[name] ?? {})
  return exports
}

function findElement(node, match) {
  if (!node?.props) return
  if (match(node)) return node
  for (const child of [node.props.children].flat()) {
    const result = findElement(child, match)
    if (result) return result
  }
}

test('only a path confirmed in the current edit is submitted, including after a delayed reset', async (t) => {
  const detail = {
    datasetId: 7,
    datasetName: 'Images',
    describe: 'Annotations',
    url: 'user/alice/demo',
    type: 'dataset',
    tags: [],
    weburl: '',
    ispublic: true,
    readOnly: true,
  }
  const schemas = loadComponent('data-create-form.tsx', {
    zod: { z },
    '@/components/agent/use-agent-form-capability': {
      defineAgentFormFields: () => (fields) => fields,
    },
  })
  const writes = []
  let form
  let hookIndex
  const hooks = []
  const { DatasetUpdateForm } = loadComponent('data-update-form.tsx', {
    'react/jsx-runtime': jsx,
    zod: { z },
    react: {
      useEffect() {},
      useRef(value) {
        return (hooks[hookIndex++] ??= { current: value })
      },
      useState(value) {
        const index = hookIndex++
        if (!(index in hooks)) hooks[index] = value
        return [
          hooks[index],
          (next) => {
            hooks[index] = next
          },
        ]
      },
    },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    'react-hook-form': { useForm: (options) => (form ??= createFormControl(options)) },
    '@hookform/resolvers/zod': { zodResolver },
    '@tanstack/react-query': {
      useQueryClient: () => ({}),
      useMutation: ({ mutationFn }) => ({ mutate: mutationFn }),
    },
    '@/components/file/data-create-form': schemas,
    '@/services/api/dataset': {
      apiDatasetUpdate: (request) => writes.push(JSON.parse(JSON.stringify(request))),
    },
  })
  const render = () => {
    hookIndex = 0
    return DatasetUpdateForm({
      initialData: detail,
      datasetId: detail.datasetId,
      loadValues: async () => detail,
    })
  }
  const submit = () => findElement(render(), (node) => node.type === 'form').props.onSubmit()
  // The controller renders no DOM. Mount it in a fragment so its watch subscriptions
  // and registration persist across a detail read that finishes after the dialog opens.
  const ownerDocument = Object.assign(new EventTarget(), {
    defaultView: { HTMLIFrameElement: class {} },
  })
  globalThis.window = ownerDocument.defaultView
  const root = createRoot(Object.assign(new EventTarget(), { nodeType: 11, ownerDocument }))
  t.after(() => {
    root.unmount()
    delete globalThis.window
  })
  let picker
  const mountPicker = () => {
    const field = findElement(render(), (node) => ['url', 'selectedUrl'].includes(node.props.name))
    flushSync(() => {
      root.render(
        jsx.jsx(Controller, {
          ...field.props,
          render: (state) => {
            const ui = field.props.render(state)
            picker = findElement(ui, (node) => typeof node.props.handleSubmit === 'function').props
            return null
          },
        })
      )
    })
  }
  const open = async () => {
    const opening = render().props.onOpenChange(true)
    mountPicker()
    await opening
    mountPicker()
  }
  const close = async () => {
    await render().props.onOpenChange(false)
    flushSync(() => root.render(null))
  }
  const choose = (id) => flushSync(() => picker.handleSubmit({ id }))

  await open()
  assert.equal(picker.resourcePath, true)
  assert.equal(picker.value, 'demo')
  await submit()
  assert.equal('url' in writes[0], false)
  assert.equal('selectedUrl' in writes[0], false)

  // Identical text can refer to another directory when resolved in the editor's own space.
  choose(detail.url)
  await submit()
  assert.equal('url' in writes[1], false)
  assert.equal(writes[1].selectedUrl, detail.url)

  await close()
  detail.url = 'public/moved-elsewhere'
  await open()
  await submit()
  assert.equal('selectedUrl' in writes[2], false)
  assert.equal(picker.value, 'moved-elsewhere')

  choose('account/cancelled')
  await close()
  await open()
  await submit()
  assert.equal('selectedUrl' in writes[3], false)
  assert.equal(picker.value, 'moved-elsewhere')
})
