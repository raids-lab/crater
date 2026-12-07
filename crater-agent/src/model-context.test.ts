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

void test("a short follow-up receives the previous turn's exact scoped job reference", () => {
  const assistant: UIMessage = {
    id: "diagnosis",
    role: "assistant",
    metadata: { agentAccountId: 7 },
    parts: [
      {
        type: "tool-get_job_diagnostic_snapshots",
        toolCallId: "diagnostic",
        state: "output-available",
        input: { jobNames: ["selected-failed-job"] },
        output: {
          executionStatus: "executed",
          dataAvailability: "complete",
          data: { results: [{ jobName: "selected-failed-job" }] },
        },
      },
    ],
  };
  const followUp: UIMessage = {
    id: "follow-up",
    role: "user",
    parts: [{ type: "text", text: "所以问题是啥？" }],
  };
  const marker =
    "Single job confirmed by the most recent job query (reference data for follow-ups): selected-failed-job";
  const context = buildModelContext([assistant, followUp], 7);
  assert.ok(
    context[0]?.parts.some(
      (part) => part.type === "text" && part.text === marker,
    ),
  );
  assert.ok(
    !JSON.stringify(buildModelContext([assistant, followUp], 8)).includes(
      marker,
    ),
  );
  const plainReply: UIMessage = {
    id: "plain-reply",
    role: "assistant",
    metadata: { agentAccountId: 7 },
    parts: [{ type: "text", text: "The same job failed." }],
  };
  const continued = buildModelContext([assistant, followUp, plainReply], 7);
  assert.ok(
    continued[2]?.parts.some(
      (part) => part.type === "text" && part.text === marker,
    ),
  );
  const failedReply: UIMessage = {
    ...plainReply,
    parts: [
      {
        type: "tool-get_job_detail",
        toolCallId: "new-subject",
        state: "output-available",
        input: { jobName: "missing-job" },
        output: { executionStatus: "failed", dataAvailability: "unavailable" },
      },
    ],
  };
  const failed = buildModelContext([assistant, followUp, failedReply], 7);
  assert.doesNotMatch(JSON.stringify(failed), /Single job confirmed/);
});

void test("only an accepted same-account clone receipt becomes the follow-up subject", () => {
  function cloneReply(phase: "confirmed" | "submitted"): UIMessage {
    return {
      id: "clone-reply",
      role: "assistant",
      metadata: { agentAccountId: 7 },
      parts: [
        {
          type: "tool-navigate_to_page",
          state: "output-available",
          toolCallId: "clone",
          input: { cloneJobName: "source-job" },
          output: {
            status: "accepted",
            submission: {
              phase,
              jobName: "new-job-reference",
              revision: "private-revision",
              requestDigest: "private-digest",
            },
          },
        },
      ],
    };
  }
  const confirmed = JSON.stringify(
    buildModelContext([cloneReply("confirmed")], 7),
  );
  assert.doesNotMatch(
    confirmed,
    /new-job-reference|private-revision|private-digest/,
  );
  const submitted = JSON.stringify(
    buildModelContext([cloneReply("submitted")], 7),
  );
  assert.match(submitted, /most recent submission receipt.*new-job-reference/);
  assert.doesNotMatch(submitted, /private-revision|private-digest/);
  const otherAccount = JSON.stringify(
    buildModelContext([cloneReply("submitted")], 8),
  );
  assert.doesNotMatch(otherAccount, /source-job|new-job-reference/);
});
