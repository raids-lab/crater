import type { ReasoningUIPart, UIMessage } from 'ai'
import type { ReactNode } from 'react'
import type { Components } from 'react-markdown'

import { MarkdownRenderer } from '@/components/form/markdown-renderer'

import { cn } from '@/lib/utils'

import { AgentReasoning } from './agent-reasoning'
import {
  AgentToolGroup,
  type AgentToolPart,
  isAgentConfirmationTool,
  isAgentMetricTrend,
} from './agent-tool-card'

const markdownComponents: Components = {
  table: ({ children, className, ...props }) => (
    <div className="border-border w-full max-w-full min-w-0 overflow-x-auto rounded-lg border">
      <table {...props} className={cn('w-full border-collapse text-sm', className)}>
        {children}
      </table>
    </div>
  ),
}

export function AgentMarkdown({ children }: { children: string }) {
  return (
    <MarkdownRenderer
      components={markdownComponents}
      className="[&_h2]:text-foreground max-w-full min-w-0 space-y-3 leading-relaxed wrap-anywhere [&_h1]:mt-4 [&_h1]:text-xl [&_h2]:mt-4 [&_h2]:text-base [&_h3]:mt-3 [&_h3]:text-sm [&_li]:my-1 [&_ol]:space-y-1 [&_ol]:pl-5 [&_pre]:max-w-full [&_pre]:p-3 [&_pre]:text-xs [&_td]:px-2.5 [&_td]:py-1.5 [&_th]:px-2.5 [&_th]:py-1.5 [&_ul]:space-y-1 [&_ul]:pl-5"
    >
      {children}
    </MarkdownRenderer>
  )
}

export function agentMessageText(message: UIMessage) {
  return message.parts
    .filter((part) => part.type === 'text')
    .map((part) => part.text)
    .join('')
}

type AssistantBlock =
  | { type: 'text'; text: string }
  | { type: 'reasoning'; part: ReasoningUIPart }
  | { type: 'tools'; parts: AgentToolPart[] }
  | { type: 'tool'; part: AgentToolPart }

export function agentAssistantBlocks(parts: UIMessage['parts']): AssistantBlock[] {
  const blocks: AssistantBlock[] = []
  for (const part of parts) {
    const previous = blocks.at(-1)
    if (part.type === 'text' && part.text) {
      if (previous?.type === 'text') previous.text += part.text
      else blocks.push({ type: 'text', text: part.text })
    } else if (
      part.type === 'reasoning' &&
      part.providerMetadata?.crater?.reasoningDisplay === true
    ) {
      blocks.push({ type: 'reasoning', part })
    } else if (part.type.startsWith('tool-')) {
      const tool = part as AgentToolPart
      if (isAgentConfirmationTool(tool.type) || isAgentMetricTrend(tool))
        blocks.push({ type: 'tool', part: tool })
      else if (previous?.type === 'tools') previous.parts.push(tool)
      else blocks.push({ type: 'tools', parts: [tool] })
    }
  }
  return blocks
}

export function AgentAssistantContent({
  blocks,
  thinking = false,
  interrupted = false,
  renderTool,
}: {
  blocks: AssistantBlock[]
  thinking?: boolean
  interrupted?: boolean
  renderTool: (part: AgentToolPart) => ReactNode
}) {
  return blocks.map((block, index) => {
    switch (block.type) {
      case 'text':
        return <AgentMarkdown key={index}>{block.text}</AgentMarkdown>
      case 'reasoning':
        return (
          <AgentReasoning
            key={index}
            part={block.part}
            thinking={thinking && block.part.state === 'streaming'}
          />
        )
      case 'tool':
        return renderTool(block.part)
      case 'tools':
        return block.parts.length === 1 ? (
          renderTool(block.parts[0])
        ) : (
          <AgentToolGroup key={index} parts={block.parts} interrupted={interrupted}>
            {block.parts.map(renderTool)}
          </AgentToolGroup>
        )
    }
  })
}
