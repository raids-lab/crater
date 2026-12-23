import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as jsx from 'react/jsx-runtime'
import ts from 'typescript'

// Exercise the component callbacks with the same query and mutation boundaries as the settings tests.
function loadComponent(path, mocks = {}) {
  const source = readFileSync(new URL('../src/' + path + '.tsx', import.meta.url), 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      jsx: ts.JsxEmit.ReactJSX,
      target: ts.ScriptTarget.ES2022,
    },
  })
  const state = []
  let index, lastKey
  const runtime = {
    'react/jsx-runtime': jsx,
    'react-i18next': { useTranslation: () => ({ t: (key) => key, i18n: {} }) },
    react: {
      useState(initial) {
        const i = index++
        if (!(i in state)) state[i] = initial
        return [
          state[i],
          (value) => {
            state[i] = typeof value === 'function' ? value(state[i]) : value
          },
        ]
      },
      useRef: (current) => (state[index++] ??= { current }),
      useEffect: () => {},
      useMemo: (factory) => factory(),
    },
    ...mocks,
  }
  const exports = {}
  new Function('exports', 'require', outputText)(
    exports,
    (name) => runtime[name] ?? new Proxy({}, { get: (_, key) => key })
  )
  return (component, props) => {
    index = 0
    let node = exports[component](props)
    // React discards a keyed child's state when the selected Pod or container changes.
    if (typeof node.type === 'function' && node.key !== lastKey) {
      state.length = 0
      lastKey = node.key
    }
    while (typeof node.type === 'function') node = node.type(node.props)
    return node
  }
}

function nodes(node) {
  return node?.props ? [node, ...[node.props.children].flat(Infinity).flatMap(nodes)] : []
}

test('missing or unreadable roles show the configuration placeholder', () => {
  const render = loadComponent('components/inference/deployment-configuration')
  for (const configuration of [undefined, { roles: null }, { roles: [] }]) {
    const result = render('DeploymentConfiguration', { service: { configuration } })
    assert.equal(result.props.title, 'kthena.detail.configUnavailable')
  }
})

test('runtime settings enforce the server duration limit and save zero independently', () => {
  const writes = []
  const render = loadComponent('routes/admin/more/-components/kthena-inference-settings', {
    '@tanstack/react-query': {
      useQueryClient: () => ({}),
      useQuery: () => ({ data: { enabled: true, maxRuntimeMinutes: 120 } }),
      useMutation: () => ({ mutate: (body) => writes.push(body) }),
    },
  })
  const find = (type) => nodes(render('KthenaInferenceSettings')).find((n) => n.type === type).props
  const submit = (value) => {
    find('Input').onChange({ target: { value } })
    find('form').onSubmit({ preventDefault() {} })
    return find('AlertDialog').open
  }
  for (const value of ['', '-1', '0.1', '120', '153722868']) assert.equal(submit(value), false)
  assert.equal(submit('153722867'), true)
  find('AlertDialog').onOpenChange(false)
  assert.equal(submit('0'), true)
  assert.deepEqual(writes, [])
  find('ConfirmationContent').onConfirm({ preventDefault() {} })
  assert.deepEqual(writes, [{ maxRuntimeMinutes: 0 }])
})

test('live logs survive EOF and copy, and clear on a switch to the previous container', async () => {
  const frame = (text) => Buffer.from(text).toString('base64')
  const output = frame('one\n') + '\n' + frame('\x1b[32m你好\x1b[0m')
  let copied, url, request, copyError
  let allowCopy = true
  const render = loadComponent('components/codeblock/log-dialog', {
    '@tanstack/react-query': {
      useQuery: (options) => {
        request = options
        return { data: 'snapshot' }
      },
      useMutation: () => ({}),
    },
    '@/services/client': {
      apiClient: {
        get: async (path) => {
          url = path
          const data = new TextEncoder().encode(output)
          return new Response(
            new ReadableStream({
              start(controller) {
                controller.enqueue(data.slice(0, 5))
                controller.enqueue(data.slice(5))
                controller.close()
              },
            })
          )
        },
      },
    },
    'usehooks-ts': {
      useCopyToClipboard: () => [
        null,
        async (text) => {
          if (!allowCopy) return false
          copied = text
          return true
        },
      ],
    },
    sonner: {
      toast: {
        info() {},
        success() {},
        error(message) {
          copyError = message
        },
      },
    },
  })
  const props = {
    namespacedName: { namespace: 'jobs', name: 'pod' },
    selectedContainer: { name: 'engine', state: { running: {} }, restartCount: 1 },
    source: {
      uid: 'pod-uid',
      path: 'kthena/inference-services/id/pods/pod',
      queryScope: ['queue'],
    },
  }
  const view = () => nodes(render('LogCard', props))
  const action = (key) => view().find((n) => n.props['aria-label'] === 'podLogs.' + key).props
  const text = () => view().find((n) => n.type === 'pre').props.children
  view()
  const initial = request.queryKey
  await action('startLive').onClick()
  assert.match(url, /containers\/engine\/log\/stream\?.*uid=pod-uid/)
  assert.equal(text(), 'one\n你好')
  await action('copy').onClick()
  assert.equal(copied, text())
  allowCopy = false
  await action('copy').onClick()
  assert.equal(copyError, 'podLogs.copyFailed')
  action('previous').onClick()
  assert.equal(text(), 'snapshot')
  assert.equal(action('startLive').disabled, true)
  action('current').onClick()
  await action('startLive').onClick()
  assert.equal(text(), 'one\n你好')
  props.source.uid = 'replacement-uid'
  assert.equal(text(), 'snapshot', 'a replacement Pod must not show the previous live log')
  await action('startLive').onClick()
  assert.match(url, /uid=replacement-uid/)
  const beforeRestart = request.queryKey
  props.selectedContainer.restartCount++
  view()
  assert.notDeepEqual(beforeRestart, initial)
  assert.notDeepEqual(request.queryKey, beforeRestart)
})
