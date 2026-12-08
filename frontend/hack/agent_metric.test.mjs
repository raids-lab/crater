/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import assert from 'node:assert/strict'
import test from 'node:test'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import * as jsxRuntime from 'react/jsx-runtime'
import { z } from 'zod'

import { loadAgentModule } from './agent_test_module.mjs'

test('metric hover displays the timestamp instead of formatting the series name as a date', async () => {
  const from = '2026-12-07T01:00:00Z'
  const at = Date.parse(from) + 60_000
  let label = at
  const recharts = {
    ResponsiveContainer: ({ children }) => children,
    LineChart: ({ children }) => children,
    CartesianGrid: () => null,
    Line: () => null,
    XAxis: () => null,
    YAxis: () => null,
    Tooltip: ({ content }) => {
      const point = { at, value: 0.5 }
      const props = {
        active: true,
        label,
        payload: [{ dataKey: 'value', value: point.value, payload: point }],
      }
      return typeof content === 'function' ? content(props) : React.cloneElement(content, props)
    },
  }
  const imports = { react: React, 'react/jsx-runtime': jsxRuntime, recharts }
  const chart = await loadAgentModule(
    '../ui/chart',
    { ...imports, '@/lib/utils': { cn: (...classes) => classes.filter(Boolean).join(' ') } },
    'tsx'
  )
  const { default: AgentMetricChart } = await loadAgentModule(
    'agent-metric-chart',
    {
      ...imports,
      'react-i18next': {
        useTranslation: () => ({
          t: (key, options) => options?.defaultValue ?? key,
          i18n: { language: 'en-US' },
        }),
      },
      zod: { z },
      '@/components/ui/button': {},
      '@/components/ui/chart': chart,
      '@/utils/formatter': {},
    },
    'tsx'
  )
  const output = {
    data: {
      trend: {
        from,
        to: '2026-12-07T01:02:00Z',
        stepSeconds: 60,
        series: [
          { metric: 'cpu', unit: 'cores', status: 'available', observed: 2, samples: [0.2, 0.5] },
        ],
      },
    },
  }
  const expected = new Intl.DateTimeFormat('en-US', {
    dateStyle: 'short',
    timeStyle: 'medium',
  }).format(at)
  const renderChart = () => renderToStaticMarkup(React.createElement(AgentMetricChart, { output }))
  assert.ok(renderChart().includes(expected))
  label = undefined
  assert.doesNotThrow(renderChart)
})
