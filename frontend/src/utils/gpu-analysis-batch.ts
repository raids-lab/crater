import type { IConfirmStopResp } from '@/services/api/gpu-analysis'

export interface ConfirmStopBatchSummary {
  stoppedIndexes: number[]
  alreadyStopped: number
  notificationFailures: number
  requestFailures: number
}

type ConfirmStopSettledResult = PromiseSettledResult<{ data: IConfirmStopResp }>

export function summarizeConfirmStopResults(
  results: ConfirmStopSettledResult[]
): ConfirmStopBatchSummary {
  const summary: ConfirmStopBatchSummary = {
    stoppedIndexes: [],
    alreadyStopped: 0,
    notificationFailures: 0,
    requestFailures: 0,
  }
  results.forEach((result, index) => {
    if (result.status === 'rejected') {
      summary.requestFailures += 1
      return
    }
    const data = result.value.data
    if (data.stopped && !data.alreadyStopped) {
      summary.stoppedIndexes.push(index)
      if (data.warning) {
        summary.notificationFailures += 1
      }
      return
    }
    if (data.alreadyStopped) {
      summary.alreadyStopped += 1
    }
  })
  return summary
}
