import { zodResolver } from '@hookform/resolvers/zod'
import * as reactQuery from '@tanstack/react-query'
import * as jotai from 'jotai'
import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import test from 'node:test'
import * as React from 'react'
import { createRoot } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'
import * as hookForm from 'react-hook-form'
import * as jsx from 'react/jsx-runtime'
import ts from 'typescript'
import { z } from 'zod'

function loadModule(file, imports) {
  const src = new URL('../src/', import.meta.url)
  const url = new URL(file, src)
  const source = readFileSync(url, 'utf8')
  const { outputText } = ts.transpileModule(source, {
    fileName: url.pathname,
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
  })
  const exports = {}
  new Function('exports', 'require', outputText)(exports, (name) => {
    if (name in imports) return imports[name]
    if (name.startsWith('.') || name.startsWith('@/')) {
      const target = name.startsWith('@/') ? new URL(name.slice(2), src) : new URL(name, url)
      const key = '@/' + target.pathname.slice(src.pathname.length).replace(/\.ts$/, '')
      if (key in imports) return imports[key]
      if (target.pathname.endsWith('.json'))
        return { default: JSON.parse(readFileSync(target, 'utf8')) }
      const tsFile = target.pathname.endsWith('.ts') ? target : new URL(target.href + '.ts')
      if (existsSync(tsFile)) return loadModule(tsFile, imports)
    }
    return {}
  })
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

function mountDatasetEditor(t, detail) {
  const records = () => ({ data: [detail] })
  const queryClient = {
    ensureQueryData: async () => records(),
    getQueryState: () => ({ fetchStatus: 'idle' }),
  }
  const router = {
    useRouter: () => ({}),
    useMatch: () => '/admin/data/' + detail.id,
  }
  const common = {
    jotai,
    '@/utils/store': {
      atomUserInfo: jotai.atom({ id: 1, username: 'alice' }),
      atomUserContext: jotai.atom({ queue: 'test' }),
      atomRouteCrumb: jotai.atom(),
    },
    '@/services/api/dataset': {},
    '@/services/api/file': {},
    'react/jsx-runtime': jsx,
    react: React,
    zod: { z },
    'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
    '@tanstack/react-query': {
      ...reactQuery,
      useQueryClient: () => queryClient,
      useIsMutating: () => 0,
      useMutation: ({ mutationFn }) => ({ mutate: mutationFn }),
      useQuery: ({ enabled }) =>
        enabled === false
          ? {}
          : {
              ...records(),
              isSuccess: true,
              isFetchedAfterMount: true,
              refetch: async () => records(),
            },
    },
  }

  // Render the actual form and React Hook Form controller; keep the surrounding
  // dialogs and controls DOM-free and expose their handlers to the test.
  const controls = {}
  function Dialog(props) {
    controls.dialog = props
    return props.open ? props.children.find((child) => child.type === DialogContent) : null
  }
  const DialogContent = ({ children }) => children.find((child) => child?.type === Form)
  const Button = () => null
  function FileSelectDialog(props) {
    controls.picker = props
    return null
  }
  function FormField(props) {
    return jsx.jsx(hookForm.Controller, {
      ...props,
      render: (state) => findElement(props.render(state), ({ type }) => type === FileSelectDialog),
    })
  }
  function Form({ children }) {
    if (children.props.hidden) return null
    controls.submit = children.props.onSubmit
    controls.cancel = findElement(
      children,
      ({ type, props }) => type === Button && props.children === 'common.cancel'
    ).props.onClick
    return findElement(children, ({ type, props }) => type === FormField && props.name === 'url')
  }
  const writes = []
  const { DatasetUpdateForm } = loadModule('components/file/data-update-form.tsx', {
    ...common,
    'react-hook-form': hookForm,
    '@hookform/resolvers/zod': { zodResolver },
    '@/components/ui/button': { Button },
    '@/components/ui/dialog': { Dialog, DialogContent },
    '@/components/ui/form': { Form, FormField },
    '@/components/file/file-select-dialog': { FileSelectDialog },
    '@/components/file/data-create-form': loadModule('components/file/data-create-form.tsx', {
      ...common,
      '@/components/agent/use-agent-form-capability': {
        defineAgentFormFields: () => (fields) => fields,
      },
    }),
    '@/services/api/dataset': {
      apiDatasetUpdate: (request) => writes.push(JSON.parse(JSON.stringify(request))),
    },
  })

  // The route and detail component supply the editor props. This keeps the path
  // assertions independent of when the caller obtains the current form values.
  let editor
  const detailPage = {
    default({ header }) {
      editor = findElement(header, ({ type }) => type === DatasetUpdateForm)
      return null
    },
  }
  const { SharedResourceTable } = loadModule('components/file/data-detail.tsx', {
    ...common,
    '@tanstack/react-router': router,
    '@/hooks/use-admin': { default: () => true },
    '@/components/layout/detail-page': detailPage,
    '@/components/file/lazy-file-tree': { getFolderTitle: (_, label) => label },
    './data-update-form': { DatasetUpdateForm },
  })
  const params = { id: String(detail.id) }
  let routeData
  const { Route } = loadModule('routes/admin/data/$id.tsx', {
    ...common,
    '@tanstack/react-router': {
      createFileRoute: () => (options) => ({
        ...options,
        useParams: () => params,
        useLoaderData: () => routeData,
        useSearch: () => ({}),
        useNavigate: () => () => {},
      }),
    },
    '@/components/file/data-detail': { SharedResourceTable },
    '@/components/layout/detail-page': detailPage,
  })

  const ownerDocument = Object.assign(new EventTarget(), {
    defaultView: { HTMLIFrameElement: class {} },
  })
  globalThis.window = ownerDocument.defaultView
  globalThis.IS_REACT_ACT_ENVIRONMENT = true
  const root = createRoot(Object.assign(new EventTarget(), { nodeType: 11, ownerDocument }))
  t.after(async () => {
    await React.act(() => root.unmount())
    delete globalThis.IS_REACT_ACT_ENVIRONMENT
    delete globalThis.window
  })
  return {
    controls,
    writes,
    async loadRoute() {
      routeData = await Route.loader({ params, context: { queryClient } })
      renderToStaticMarkup(jsx.jsx(Route.component, {}))
      assert.ok(editor)
      await React.act(() => root.render(editor))
    },
  }
}

test('only a path confirmed in the current edit is submitted', async (t) => {
  const detail = {
    id: 7,
    name: 'Images',
    describe: 'Annotations',
    url: 'user/alice/demo',
    type: 'dataset',
    userInfo: { username: 'alice' },
    extra: { editable: false },
  }
  const { controls, writes, loadRoute } = mountDatasetEditor(t, detail)
  const metadataUpdate = {
    datasetId: detail.id,
    name: detail.name,
    describe: detail.describe,
    type: 'dataset',
    tags: [],
    weburl: '',
    ispublic: true,
    editable: false,
  }
  const submit = async (expected = metadataUpdate) => {
    const previousCount = writes.length
    await React.act(() => controls.submit())
    assert.equal(writes.length, previousCount + 1)
    assert.deepEqual(writes.at(-1), expected)
  }
  const open = () => React.act(() => controls.dialog.onOpenChange(true))
  const close = () => React.act(() => controls.dialog.onOpenChange(false))
  const choose = (id) => React.act(() => controls.picker.handleSubmit({ id }))

  await loadRoute()
  await open()
  assert.equal(controls.picker.resourcePath, true)
  assert.equal(controls.picker.value, 'demo')
  await submit()

  // Identical text can refer to another directory when resolved in the editor's own space.
  await choose(detail.url)
  await submit({ ...metadataUpdate, selectedUrl: detail.url })

  await close()
  detail.url = 'public/moved-elsewhere'
  await loadRoute()
  await open()
  assert.equal(controls.picker.value, 'moved-elsewhere')
  await submit()

  await choose('account/cancelled')
  assert.equal(controls.picker.value, 'cancelled')
  await React.act(() => controls.cancel())
  assert.equal(controls.dialog.open, false)
  assert.equal(writes.length, 3)

  await open()
  assert.equal(controls.picker.value, 'moved-elsewhere')
  await submit()
})
