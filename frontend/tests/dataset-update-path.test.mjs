import { zodResolver } from '@hookform/resolvers/zod'
import * as reactQuery from '@tanstack/react-query'
import * as jotai from 'jotai'
import assert from 'node:assert/strict'
import test from 'node:test'
import * as React from 'react'
import { createRoot } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'
import * as hookForm from 'react-hook-form'
import * as jsx from 'react/jsx-runtime'
import { z } from 'zod'

import { datasetFieldsSchema } from '../src/components/file/dataset-form-schema.ts'
import { compileComponent, findElement } from './component-fixtures.mjs'

const loadModule = (file, imports) =>
  compileComponent(file, { loadLocalDependencies: true })(imports)

function mountDatasetEditor(t, detail) {
  const records = () => ({ data: [detail] })
  const queryClient = {
    ensureQueryData: async () => records(),
    getQueryCache: () => ({ find: () => ({}) }),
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
  function Input(props) {
    controls.weburl = props
    return null
  }
  function FormField(props) {
    return jsx.jsx(hookForm.Controller, {
      ...props,
      render: (state) =>
        findElement(props.render(state), ({ type }) => type === FileSelectDialog || type === Input),
    })
  }
  const { DatasetFormFields } = loadModule('components/file/dataset-form-fields.tsx', {
    ...common,
    'react-hook-form': hookForm,
    '@/components/ui/form': { FormField },
    '@/components/ui/input': { Input },
    './file-select-dialog': { FileSelectDialog },
  })
  function TestedFields(props) {
    const fields = DatasetFormFields(props)
    return jsx.jsxs(jsx.Fragment, {
      children: ['url', 'weburl'].map((name) =>
        React.cloneElement(
          findElement(fields, (node) => node.props.name === name),
          { key: name }
        )
      ),
    })
  }
  function Form({ children, ...methods }) {
    if (children.props.hidden) return null
    controls.submit = children.props.onSubmit
    controls.cancel = findElement(
      children,
      ({ type, props }) => type === Button && props.children === 'common.cancel'
    ).props.onClick
    const fields = findElement(children, ({ type }) => type === DatasetFormFields)
    return jsx.jsx(hookForm.FormProvider, {
      ...methods,
      children: jsx.jsx(TestedFields, fields.props),
    })
  }
  const writes = []
  const { DatasetUpdateForm } = loadModule('components/file/data-update-form.tsx', {
    ...common,
    'react-hook-form': hookForm,
    '@hookform/resolvers/zod': { zodResolver },
    '@/components/ui/button': { Button },
    '@/components/ui/dialog': { Dialog, DialogContent },
    '@/components/ui/form': { Form },
    '@/components/file/dataset-form-fields': { DatasetFormFields },
    '@/components/file/dataset-form-schema': { datasetFieldsSchema },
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
    extra: { editable: false, weburl: 'https://example.com/repository' },
  }
  const { controls, writes, loadRoute } = mountDatasetEditor(t, detail)
  const metadataUpdate = {
    datasetID: detail.id,
    name: detail.name,
    describe: detail.describe,
    tags: [],
    weburl: detail.extra.weburl,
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
  assert.equal(controls.weburl.value, detail.extra.weburl)
  await React.act(() => controls.weburl.onChange({ target: { value: '' } }))
  await submit({ ...metadataUpdate, weburl: '' })
})
