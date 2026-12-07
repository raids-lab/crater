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
export type ToolStatus =
  | 'waiting'
  | 'success'
  | 'partial'
  | 'error'
  | 'cancelled'
  | 'reused'
  | 'skipped'
  | 'unavailable'

export function resolveToolStatus(
  state: string,
  output: Record<string, unknown>,
  actionError?: string
): ToolStatus {
  if (actionError || state === 'output-error') return 'error'
  if (['failed', 'options-error'].includes(String(output.assistanceStatus))) return 'error'
  if (output.assistanceStatus === 'canceled') return 'cancelled'
  if (['waiting', 'running', 'proposed'].includes(String(output.assistanceStatus))) return 'waiting'
  if (state !== 'output-available') return 'waiting'
  if (output.executionStatus === 'skipped') return 'skipped'
  if (output.executionStatus === 'failed' || output.status === 'error') return 'error'
  if (output.dataAvailability === 'unavailable' || output.status === 'unavailable')
    return 'unavailable'
  if (output.dataAvailability === 'partial' || output.status === 'partial') return 'partial'
  if (output.status === 'partial-error') {
    return typeof output.succeeded === 'number' && output.succeeded > 0 ? 'partial' : 'error'
  }
  if (output.executionStatus === 'reused') return 'reused'
  return ['rejected', 'superseded'].includes(String(output.status)) ? 'cancelled' : 'success'
}

export function resolveToolGroupStatus(statuses: readonly ToolStatus[]): ToolStatus {
  if (statuses.includes('waiting')) return 'waiting'
  if (
    statuses.includes('partial') ||
    (statuses.some((status) => status === 'success' || status === 'reused') &&
      statuses.some((status) => ['error', 'unavailable', 'skipped'].includes(status)))
  ) {
    return 'partial'
  }
  for (const status of ['error', 'unavailable', 'skipped', 'reused', 'cancelled'] as const) {
    if (statuses.includes(status)) return status
  }
  return 'success'
}
