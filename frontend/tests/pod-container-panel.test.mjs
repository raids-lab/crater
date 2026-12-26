// Copyright 2026 The Crater Project Team, RAIDS-Lab
import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { renderToStaticMarkup } from 'react-dom/server'

import {
  advance,
  httpError,
  interval,
  jsx,
  load,
  logOptions,
  observedHook,
  pod,
  queryClient,
  running,
  selectionHook,
  waiting,
} from './helpers/pod-logs.mjs'

function selectionHarness() {
  let selection
  let options
  let response
  const useSelection = selectionHook(
    (next) => {
      options = next
      return { data: response && next.select(response) }
    },
    {
      useState: () => [selection, (next) => (selection = next)],
    }
  )
  return {
    render(containers, name = pod.name, options) {
      response = containers && { data: { containers } }
      return useSelection(pod.namespace, name, options)
    },
    refetchInterval(queryStatus = response ? 'success' : 'pending', error = httpError(503)) {
      return options.refetchInterval({ state: { status: queryStatus, data: response, error } })
    },
  }
}

for (const name of ['custom', 'jupyter']) {
  test(`${name} logs use the running state when the same container finishes starting`, () => {
    const page = selectionHarness()
    const waiting = { name, state: { waiting: { reason: 'ContainerCreating' } } }
    const running = { name, state: { running: {} } }

    assert.equal(page.render([]).selectedContainer, undefined)
    assert.equal(page.refetchInterval(), interval)
    assert.equal(page.render([waiting]).selectedContainer, waiting)
    assert.equal(page.refetchInterval('error'), interval)

    assert.equal(page.render([running]).selectedContainer, running)
    assert.equal(page.refetchInterval(), false)
  })
}

test('an explicit container follows fresh data and does not carry over to another Pod', () => {
  const page = selectionHarness()
  const primary = { name: 'primary', state: { running: {} } }
  const sidecar = { name: 'sidecar', state: { waiting: {} } }
  const refreshed = { ...sidecar, state: { running: {} } }

  page.render([primary, sidecar]).setSelectedContainer(sidecar)
  assert.equal(page.render([primary, sidecar]).selectedContainer, sidecar)
  assert.equal(page.refetchInterval(), interval)
  assert.equal(page.render([primary, refreshed]).selectedContainer, refreshed)
  assert.equal(page.refetchInterval(), false)
  assert.equal(page.render([primary, refreshed], 'another-pod').selectedContainer, primary)
})

test('terminal dialogs do not poll container startup', () => {
  const page = selectionHarness()
  const init = { name: 'init', isInitContainer: true, state: { running: {} } }
  assert.equal(
    page.render([init], pod.name, { watchStartup: false, allowInitFallback: false })
      .selectedContainer,
    undefined
  )
  assert.equal(page.refetchInterval(), false)
})

test('logs select the Init Container until an app container appears, even if init fails', () => {
  const page = selectionHarness()
  const init = { name: 'init', isInitContainer: true, state: { running: {} } }
  const failed = { ...init, state: { terminated: { exitCode: 1 } } }

  assert.equal(page.render([init]).selectedContainer, init)
  assert.equal(page.render([failed]).selectedContainer, failed)
  assert.ok(logOptions().canReadContainerLogs(failed))
  assert.equal(page.refetchInterval(), interval)
  assert.equal(page.render([failed, running]).selectedContainer, running)
  assert.equal(page.refetchInterval(), false)
})

test('explicit Init Container selection persists when an app container appears', () => {
  const page = selectionHarness()
  const init = { name: 'init', isInitContainer: true, state: { terminated: { exitCode: 0 } } }
  page.render([init]).setSelectedContainer(init)
  assert.equal(page.render([init, waiting]).selectedContainer, init)
  assert.equal(page.refetchInterval(), interval)
  assert.equal(page.render([init, running]).selectedContainer, init)
  assert.equal(page.refetchInterval(), false)
})
test('container discovery continues polling after a failed request with no cached data', async (t) => {
  const client = queryClient(t)
  let calls = 0
  const options = logOptions({
    apiGetPodContainers: async () => {
      if (++calls === 1) throw httpError(503)
      return { data: { containers: [waiting] } }
    },
  })
  const useSelection = selectionHook(
    observedHook(t, client),
    {
      useState: () => [undefined, () => {}],
    },
    options
  )
  const render = () => useSelection(pod.namespace, pod.name)
  render()
  await setImmediate()
  assert.equal(render().error.response.status, 503)
  await advance(t)
  assert.equal(render().selectedContainer.name, waiting.name)
  assert.equal(render().error, null)
})

test('missing containers stop polling when the workload is finished and recover during startup', async (t) => {
  const client = queryClient(t)
  let calls = 0
  const options = logOptions({
    apiGetPodContainers: async () => {
      if (++calls <= 2) throw httpError(500)
      if (calls === 3) throw httpError(404)
      return { data: { containers: [waiting] } }
    },
  })
  const useSelection = selectionHook(
    observedHook(t, client),
    { useState: () => [undefined, () => {}] },
    options
  )
  const render = (watchStartup) => useSelection(pod.namespace, pod.name, { watchStartup })
  render(false)
  await setImmediate()
  await advance(t)
  assert.equal(calls, 1)
  assert.equal(render(false).error.response.status, 500)
  await render(false).refetch()
  assert.equal(calls, 2)

  render(true)
  await advance(t, 2)
  assert.equal(render(true).error.response.status, 404)
  await advance(t, 3)
  assert.equal(render(true).selectedContainer.name, waiting.name)
  assert.equal(calls, 4)
})

test('the inline log page offers manual retry before any container data has loaded', async (t) => {
  const client = queryClient(t)
  let calls = 0
  const options = logOptions({
    apiGetPodContainers: async () => {
      if (++calls === 1) throw new Error('HTTP 503')
      return { data: { containers: [running] } }
    },
  })
  const useSelection = selectionHook(
    observedHook(t, client),
    {
      useState: () => [undefined, () => {}],
    },
    options
  )
  const { PodContainerLoadState, PodContainerPanel } = load(
    'components/codeblock/pod-container-dialog.tsx',
    {
      'react/jsx-runtime': jsx,
      'react-i18next': { useTranslation: () => ({ t: (key) => key }) },
      '@/lib/utils': { cn: (...classes) => classes.join(' ') },
      '@/components/ui/button': { Button: 'button' },
      '@/services/client': { getApiErrorData: () => undefined },
      '@/hooks/use-account-list-scope': {
        useAccountListScope: () => ({ scope: 'fixture', isCurrentScope: () => true }),
      },
      '../icon/loading-circle-icon': { default: () => jsx.jsx('span', {}) },
      './use-pod-container-selection': { usePodContainerSelection: useSelection },
    }
  )
  const { default: DetailPageLog } = load('components/codeblock/detail-page-log.tsx', {
    'react/jsx-runtime': jsx,
    './pod-container-dialog': { PodContainerPanel },
  })
  const render = () => {
    const panel = DetailPageLog({ namespacedName: pod })
    assert.equal(panel.type, PodContainerPanel)
    return panel.type(panel.props)
  }
  render()
  await setImmediate()
  const failure = render()
  assert.equal(failure.type, PodContainerLoadState)
  const placeholder = PodContainerLoadState(failure.props)
  assert.match(
    renderToStaticMarkup(placeholder),
    /role="alert".*containerLoadError.*dataList.retry/
  )
  placeholder.props.children[1].props.onClick()
  await setImmediate()
  assert.equal(calls, 2)
  assert.notEqual(render().type, PodContainerLoadState)
})
