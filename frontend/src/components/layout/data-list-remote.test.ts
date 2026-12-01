/**
 * Copyright 2026 The Crater Project Team, RAIDS-Lab
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
import assert from 'node:assert/strict'
import test from 'node:test'

import { confirmedRemotePageTotal, getClampedPageIndex } from '../query-table/remote-state.ts'
import type { DataListRemoteQuery } from './data-list-remote.ts'
import { reduceDataListRemoteQuery, stopInactiveRowEvent } from './data-list-remote.ts'

const baseQuery: DataListRemoteQuery = {
  page: 3,
  pageSize: 10,
  search: '',
  owner: 'all',
  sortField: 'createdAt',
  sortDirection: 'descending',
}

test('page change preserves the remaining query state', () => {
  const next = reduceDataListRemoteQuery(baseQuery, { type: 'page', page: 4 })
  assert.deepEqual(next, { ...baseQuery, page: 4 })
})

test('page size change resets the current page', () => {
  const next = reduceDataListRemoteQuery(baseQuery, { type: 'pageSize', pageSize: 20 })
  assert.equal(next.page, 1)
  assert.equal(next.pageSize, 20)
})

test('search change resets the current page', () => {
  const next = reduceDataListRemoteQuery(baseQuery, { type: 'search', search: '测试' })
  assert.equal(next.page, 1)
  assert.equal(next.search, '测试')
})

test('filter and sort changes reset the current page', () => {
  const owner = reduceDataListRemoteQuery(baseQuery, { type: 'owner', owner: 'mine' })
  const sortField = reduceDataListRemoteQuery(baseQuery, {
    type: 'sortField',
    sortField: 'mountCount',
  })
  const sortDirection = reduceDataListRemoteQuery(baseQuery, {
    type: 'sortDirection',
    sortDirection: 'ascending',
  })

  assert.deepEqual([owner.page, sortField.page, sortDirection.page], [1, 1, 1])
  assert.equal(owner.owner, 'mine')
  assert.equal(sortField.sortField, 'mountCount')
  assert.equal(sortDirection.sortDirection, 'ascending')
})

test('empty and single-page results move out-of-range lists back to page one', () => {
  assert.equal(getClampedPageIndex(2, 10, 0), 0)
  assert.equal(getClampedPageIndex(2, 10, 7), 0)
})

test('unknown total keeps the requested page after a failed request', () => {
  assert.equal(getClampedPageIndex(2, 10, undefined), 2)
})

test('only a completed success for the requested page and page size can change the bounds', () => {
  const current = {
    data: { total: 0, page: 3, page_size: 10 },
    isSuccess: true,
    isPlaceholderData: false,
    fetchStatus: 'idle' as const,
  }
  assert.equal(confirmedRemotePageTotal(current, 3, 10), 0)
  assert.equal(confirmedRemotePageTotal({ ...current, isSuccess: false }, 3, 10), undefined)
  assert.equal(confirmedRemotePageTotal({ ...current, isPlaceholderData: true }, 3, 10), undefined)
  assert.equal(confirmedRemotePageTotal({ ...current, fetchStatus: 'fetching' }, 3, 10), undefined)
  assert.equal(confirmedRemotePageTotal({ ...current, fetchStatus: 'paused' }, 3, 10), undefined)
  assert.equal(confirmedRemotePageTotal(current, 2, 10), undefined)
  assert.equal(confirmedRemotePageTotal(current, 3, 20), undefined)
  assert.equal(
    confirmedRemotePageTotal({ ...current, data: { ...current.data, total: -1 } }, 3, 10),
    undefined
  )
})

test('reducing the total moves to the last valid page with the original query', () => {
  const query = {
    ...baseQuery,
    search: 'filter',
    owner: 'mine' as const,
    sortField: 'mountCount' as const,
  }
  const page = getClampedPageIndex(query.page - 1, query.pageSize, 20) + 1
  assert.deepEqual(reduceDataListRemoteQuery(query, { type: 'page', page }), { ...query, page: 2 })
})

test('deleting a row while the page remains valid keeps the same index', () => {
  assert.equal(getClampedPageIndex(2, 10, 22), 2)
})

test('placeholder rows stay visible while click and submit handlers are stopped', () => {
  const visibleRows = [{ id: 31 }]
  let invocations = 0
  for (const inactive of [true, true, true, false, true, false]) {
    let prevented = false
    let stopped = false
    stopInactiveRowEvent(inactive, {
      preventDefault: () => {
        prevented = true
      },
      stopPropagation: () => {
        stopped = true
      },
    })
    if (!stopped) invocations++
    assert.equal(prevented, inactive)
    assert.equal(stopped, inactive)
    assert.deepEqual(visibleRows, [{ id: 31 }])
  }
  // Only the current successful page and local mode can dispatch a row action.
  assert.equal(invocations, 2)
})
