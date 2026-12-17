// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

function dashboard(name) {
  const file = new URL('../dashboards/crater-' + name + '-dashboard.json', import.meta.url)
  const dashboard = JSON.parse(readFileSync(file, 'utf8'))
  const variables = Object.fromEntries(dashboard.templating.list.map((v) => [v.name, v]))
  const panels = dashboard.panels.flatMap((p) => [p, ...(p.panels ?? [])])
  const expressions = panels.flatMap((p) => p.targets?.map((t) => t.expr) ?? [])
  assert.ok(expressions.length)
  return { variables, expressions }
}

for (const name of ['job-basic', 'job-nvidia', 'pod']) {
  test(name + ' uses single-line Grafana 11 Query Result variables', () => {
    const { variables } = dashboard(name)
    const queries = Object.values(variables).filter((v) => v.type === 'query')
    assert.equal(queries.length, name === 'job-nvidia' ? 5 : 4)
    for (const v of queries) {
      assert.equal(v.query.query, v.definition, v.name)
      assert.match(v.definition, /^query_result\((.+)\)\s*$/, v.name)
      assert.doesNotMatch(v.definition, /[\r\n]/, v.name)
      assert.equal(v.query.qryType, 3, v.name)
      assert.equal(v.query.refId, 'PrometheusVariableQueryEditor-VariableQuery', v.name)
      assert.equal(v.refresh, 2)
      assert.ok(v.regex)
    }
  })

  test(name + ' defaults legacy links to all nonempty namespaces and accepts an explicit namespace', () => {
    const { variables, expressions } = dashboard(name)
    const ns = variables.namespace
    assert.equal(ns.type, 'query')
    assert.equal(ns.includeAll, true)
    assert.equal(ns.allValue, '.+')
    assert.deepEqual(ns.current, { text: 'All', value: '$__all' })
    assert.match(ns.definition, /max_over_time\(kube_pod_info\{namespace!=""\}\[\$__range\]\)/)
    const dependentQueries = Object.values(variables)
      .filter((v) => v.type === 'query' && v !== ns)
      .map((v) => v.definition)
    for (const expr of [...expressions, ...dependentQueries]) {
      assert.doesNotMatch(expr, /namespace="\$namespace"|crater-workspace/)
      for (const [, selector] of expr.matchAll(/\{([^{}]+)\}/g)) {
        assert.match(selector, /\b(?:exported_)?namespace=~"\$namespace"/)
      }
    }
  })
}

test('deployment dashboards pass the workload namespace for both overview and individual Pods', () => {
  for (const file of ['detail.tsx', 'pods.tsx']) {
    const path = new URL('../../frontend/src/components/deployment/' + file, import.meta.url)
    assert.ok(readFileSync(path, 'utf8').includes('&var-namespace=${encodeURIComponent(d.namespace)}'))
  }
})

for (const name of ['job-basic', 'job-nvidia']) {
  test(name + ' scopes the historical node, workload and Pod options by exact owner', () => {
    const { variables: v, expressions } = dashboard(name)
    assert.equal(v.workload_kind.current.value, 'Job')
    assert.deepEqual(v.workload_kind.options.map((o) => o.value), ['Job', 'Deployment'])
    for (const key of ['node_name', 'job', 'pod']) {
      const q = v[key].definition
      assert.match(q, /max_over_time\(kube_pod_info\{namespace=~"\$namespace", created_by_kind="Job"/)
      assert.match(q, /created_by_kind="ReplicaSet"/)
      assert.match(q, /kube_replicaset_owner\{namespace=~"\$namespace", owner_kind="Deployment", owner_is_controller="true"/)
      assert.match(q, /and on \(namespace, created_by_name\)/)
      assert.match(q, /"created_by_name", "\$1", "replicaset"/)
      assert.match(q, /"created_by_kind", "\$workload_kind"/)
      assert.match(q, /"owner_kind", "\$workload_kind"/)
      assert.match(q, /\[\$__range\]/)
    }
    assert.match(v.pod.definition, /created_by_name="\$job"/)
    assert.match(v.pod.definition, /owner_name="\$job"/)
    assert.match(v.pod.definition, /or on \(\).*"__no_pods__"/)
    assert.equal(v.pod.current.value, '$__all')
    assert.ok(v.pod.multi && v.pod.includeAll && !v.pod.allValue)
    for (const expr of expressions) {
      assert.doesNotMatch(expr, /\$deployment_|\$host\b/)
      for (const [, selector] of expr.matchAll(/\{([^{}]+)\}/g)) {
        assert.match(selector, /namespace=~"\$namespace"/)
        assert.match(selector, /pod=~"\$pod"/)
        assert.match(selector, /pod!=""/)
      }
    }
  })
}

for (const name of ['job-nvidia', 'pod']) {
  test(name + ' DCGM queries never fall back to exporter labels when workload labels exist', () => {
    const { variables, expressions } = dashboard(name)
    const gpu = expressions.filter((q) => q.includes('DCGM_'))
    assert.ok(gpu.length)
    for (const expr of [...gpu, variables.gpu.definition]) {
      const selectors = [...expr.matchAll(/DCGM_\w+\{([^}]+)\}/g)]
      assert.ok(selectors.length >= 4)
      for (const [, s] of selectors) {
        const pod = name === 'pod' ? '="$pod_name"' : '=~"$pod"'
        assert.ok(s.includes('exported_pod' + pod) || s.includes('exported_pod="", pod' + pod))
        assert.ok(s.includes('exported_namespace=~"$namespace"') ||
          s.includes('exported_namespace="", namespace=~"$namespace"'))
        if (expr !== variables.gpu.definition) assert.match(s, /gpu=~"\$gpu"/)
      }
      if (expr !== variables.gpu.definition) assert.match(expr, /"Hostname", "\$1", "hostname"/)
    }
    if (name === 'pod') {
      for (const expr of expressions.filter((q) => !q.includes('DCGM_'))) {
        assert.match(expr, /namespace=~"\$namespace", pod="\$pod_name", pod!=""/)
      }
    }
  })
}
