import type {
  AdminAgentAuditDetail,
  AdminAgentAuditMessage,
  AdminAgentAuditRun,
} from '@/services/api/agent'

export type AuditRunEntry = { run: AdminAgentAuditRun; sequence: number; missingReply?: boolean }

type AuditMessageEntry = {
  message: AdminAgentAuditMessage
  runSequence?: number
  executions: AuditRunEntry[]
}

type AuditTurn = { sequence?: number; entries: AuditMessageEntry[] }

export function buildAgentAuditTimeline({ messages, runs }: AdminAgentAuditDetail) {
  const messageIds = new Set(messages.map((message) => message.id))
  const runsWithText = new Set(
    messages
      .filter((message) => message.text || message.actionSummary)
      .map((message) => message.runId)
  )
  const runNumbers = new Map<string, number>()
  const runsByTrigger = new Map<string, AuditRunEntry[]>()
  const earlierRuns: AuditRunEntry[] = []
  const unmatchedRuns: AuditRunEntry[] = []

  runs.forEach((run, index) => {
    const entry = { run, sequence: index + 1 }
    runNumbers.set(run.id, entry.sequence)
    if (run.superseded) {
      earlierRuns.push(entry)
    } else if (!messageIds.has(run.triggerMessageId)) {
      unmatchedRuns.push(entry)
    } else {
      const entries = runsByTrigger.get(run.triggerMessageId) ?? []
      const missingReply =
        !run.formAssistance &&
        (run.status === 'failed' || run.status === 'canceled') &&
        !runsWithText.has(run.id)
      entries.push({ ...entry, missingReply })
      runsByTrigger.set(run.triggerMessageId, entries)
    }
  })

  const turns: AuditTurn[] = []
  let sequence = 0
  for (const message of messages) {
    let turn = turns.at(-1)
    if (message.role === 'user' || !turn) {
      turn = { sequence: message.role === 'user' ? ++sequence : undefined, entries: [] }
      turns.push(turn)
    }
    turn.entries.push({
      message,
      runSequence: message.runId ? runNumbers.get(message.runId) : undefined,
      executions: runsByTrigger.get(message.id) ?? [],
    })
  }
  return { turns, earlierRuns, unmatchedRuns }
}
