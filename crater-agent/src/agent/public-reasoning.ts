import type { TextStreamPart, ToolSet } from "ai";
import { z } from "zod";

const providerChunk = z.object({
  choices: z.array(
    z.object({
      delta: z.object({ reasoning_details: z.array(z.unknown()) }).nullish(),
    }),
  ),
});
const publicSummary = z.object({
  type: z.literal("reasoning.summary"),
  summary: z.string(),
});

const maxSummaryLength = 2_000;
const completeSentence = /[。！？\n]|[.!?](?=\s)/;
const internalOrSecret =
  /system[ -]*(prompt|message|instruction)|developer[ -]*(message|instruction)|(?:系统|开发者)(?:提示词|消息|指令)|<\/?(?:think|system|developer)>|\b(?:authorization|bearer|api[ _-]?key|access[ _-]?token|password|private[ _-]?key)\b|密钥|令牌|密码|\b(?:sk-[\w-]+|gh[pousr]_[\w]+)|[a-z][a-z0-9+.-]*:\/\/[^/\s]+:[^/\s]+@/i;

// SDK reasoning deltas are provider internals. Only the documented, typed
// upstream summary can supply visible text, and never provider metadata.
export function publicReasoningStream(
  stream: ReadableStream<TextStreamPart<ToolSet>>,
): ReadableStream<TextStreamPart<ToolSet>> {
  let active:
    | { id: string; startedAt: number; pending: string; received: number }
    | undefined;

  const start = (
    controller: TransformStreamDefaultController<TextStreamPart<ToolSet>>,
  ) => {
    if (active) return;
    active = {
      id: crypto.randomUUID(),
      startedAt: performance.now(),
      pending: "",
      received: 0,
    };
    controller.enqueue({
      type: "reasoning-start",
      id: active.id,
      providerMetadata: { crater: { reasoningDisplay: true } },
    });
  };

  const publish = (
    controller: TransformStreamDefaultController<TextStreamPart<ToolSet>>,
    id: string,
    sentence: string,
  ) => {
    if (!sentence.trim() || internalOrSecret.test(sentence)) return;
    controller.enqueue({ type: "reasoning-delta", id, text: sentence });
  };

  const end = (
    controller: TransformStreamDefaultController<TextStreamPart<ToolSet>>,
  ) => {
    if (!active) return;
    if (active.received <= maxSummaryLength)
      publish(controller, active.id, active.pending);
    controller.enqueue({
      type: "reasoning-end",
      id: active.id,
      providerMetadata: {
        crater: {
          reasoningDisplay: true,
          durationMs: Math.round(performance.now() - active.startedAt),
        },
      },
    });
    active = undefined;
  };

  return stream.pipeThrough(
    new TransformStream({
      transform(part, controller) {
        if (part.type === "raw") {
          const raw = providerChunk.safeParse(part.rawValue);
          if (!raw.success) return;
          for (const detail of raw.data.choices[0]?.delta?.reasoning_details ??
            []) {
            const summary = publicSummary.safeParse(detail);
            if (!summary.success || !summary.data.summary) continue;
            start(controller);
            if (!active) return;
            active.received += summary.data.summary.length;
            if (active.received > maxSummaryLength) continue;
            active.pending += summary.data.summary;
            let match: RegExpExecArray | null;
            while ((match = completeSentence.exec(active.pending)) !== null) {
              const offset = match.index + 1;
              publish(controller, active.id, active.pending.slice(0, offset));
              active.pending = active.pending.slice(offset);
            }
          }
          return;
        }
        if (part.type === "reasoning-start") return start(controller);
        if (part.type === "reasoning-delta" || part.type === "reasoning-file")
          return;
        if (part.type === "reasoning-end") return end(controller);
        if (
          part.type === "text-start" ||
          part.type.startsWith("tool-") ||
          ["finish-step", "finish", "error", "abort"].includes(part.type)
        )
          end(controller);
        controller.enqueue(part);
      },
      flush: end,
    }),
  );
}
