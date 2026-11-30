import assert from "node:assert/strict";
import { test } from "node:test";
import type { UIMessage } from "ai";
import { buildModelContext } from "./model-context.js";

void test("shared context retains query time and references only for the originating account", () => {
  const answer: UIMessage = {
    id: "answer",
    role: "assistant",
    metadata: {
      agentAccountId: 7,
      agentObservedAt: "2026-12-01T00:00:00Z",
      agentRunId: "source-run",
    },
    parts: [
      { type: "reasoning", text: "private reasoning" },
      { type: "text", text: "Query summary" },
      {
        type: "tool-list_nodes",
        toolCallId: "read",
        state: "output-available",
        input: {},
        output: [{ gpu: "v100", remaining: 2 }],
      },
      {
        type: "tool-navigate_to_page",
        toolCallId: "nav",
        state: "input-available",
        input: { path: "/portal/jobs/new/jupyter-job" },
      },
    ],
  };
  const scoped = buildModelContext([answer], 7);
  const text = JSON.stringify(scoped);
  assert.match(text, /v100/);
  assert.match(text, /2026-12-01T00:00:00Z/);
  assert.match(text, /source-run/);
  assert.match(text, /untrusted history/);
  assert.doesNotMatch(text, /private reasoning/);
  assert.ok(scoped[0]?.parts.every((part) => part.type === "text"));
  assert.doesNotMatch(JSON.stringify(buildModelContext([answer], 8)), /v100/);
});
