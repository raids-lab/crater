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
import assert from "node:assert/strict";
import { test } from "node:test";
import { boundToolEvidence } from "../tools/result.js";
import {
  type Call,
  fixture,
  assertNoTools,
} from "./execution-control-fixture.js";

void test("real SSE: dependent and parallel queries obey the execution cap and summarize partial evidence", async (t) => {
  const env = await fixture(
    t,
    (step, request) => {
      if (step === 1) return [["list_nodes", {}]];
      if (step === 2) {
        assert.match(JSON.stringify(request.messages), /verified/);
        return [
          ["get_node_capacity", { nodeName: "first" }],
          ["get_node_health", { nodeName: "second" }],
          ["get_resource_quota", {}],
        ];
      }
      assertNoTools(request);
      assert.match(JSON.stringify(request.messages), /query_unavailable/);
      assert.match(JSON.stringify(request.messages), /call_limit/);
      return "Summary with partial evidence";
    },
    { failPath: "/health", toolDelay: 20 },
  );

  const stream = await (
    await env.chat({
      maxToolCalls: 3,
      maxConcurrentToolCalls: 2,
    })
  ).text();
  assert.match(stream, /Summary with partial evidence/);
  assert.doesNotMatch(stream, /private upstream details/);
  assert.equal(env.backend.length, 3);
  assert.equal(env.peak, 2);
  assert.equal(env.requests.length, 3);
  assert.equal(env.completions[0]?.status, "completed");
});

void test("real SSE: equivalent concurrent inputs coalesce and a repeat-only loop ends", async (t) => {
  const env = await fixture(t, (step, request) => {
    if (step <= 3) {
      return [
        ["list_jobs", { statuses: ["Pending", "Running"] }],
        [
          "list_jobs",
          {
            statuses: ["Running", "Pending", "Pending"],
            page: 1,
            pageSize: 20,
            scope: "all",
          },
        ],
      ];
    }
    assertNoTools(request);
    return "Earlier tool result reused";
  });
  const stream = await (await env.chat()).text();
  assert.match(stream, /Earlier tool result reused/);
  assert.match(stream, /"executionStatus":"reused"/);
  assert.equal(env.backend.length, 1);
  assert.equal(env.requests.length, 4);
});

void test("real SSE: empty and partial evidence advance the run while fully omitted data does not", async (t) => {
  const env = await fixture(
    t,
    (step, request) => {
      const history = JSON.stringify(request.messages);
      const latestToolMessage = request.messages.findLast(
        ({ role }) => role === "tool",
      );
      const evidence =
        latestToolMessage && typeof latestToolMessage.content === "string"
          ? (JSON.parse(latestToolMessage.content) as {
              dataAvailability: string;
              data: unknown;
            })
          : undefined;
      if (step === 1) return [["list_nodes", {}]];
      if (step === 2) {
        assert.equal(evidence?.dataAvailability, "complete");
        assert.deepEqual(evidence.data, []);
        return [["get_node_capacity", { nodeName: "partial" }]];
      }
      if (step === 3) {
        assert.equal(evidence?.dataAvailability, "partial");
        return [["get_node_capacity", { nodeName: "omitted" }]];
      }
      assertNoTools(request);
      assert.equal(evidence?.dataAvailability, "unavailable");
      assert.match(history, /no_progress/);
      return "Empty and partial evidence retained";
    },
    {
      toolReply: (path) =>
        path.includes("omitted")
          ? { tooLarge: "x".repeat(50_000) }
          : path.includes("partial")
            ? { items: [{ name: "visible" }], truncated: true }
            : [],
    },
  );
  const stream = await (await env.chat({ maxRepeatedToolCalls: 1 })).text();
  assert.match(stream, /Empty and partial evidence retained/);
  assert.equal(env.backend.length, 3);
  assert.equal(env.requests.length, 4);
});

void test("real SSE: explicit refresh is limited and a different run executes again", async (t) => {
  const env = await fixture(t, (step, request) => {
    switch ((step - 1) % 4) {
      case 0:
        return [["list_models", { search: " Qwen " }]];
      case 1:
      case 2:
        return [["list_models", { search: "Qwen", refresh: true }]];
      default:
        assertNoTools(request);
        return "Refresh checked";
    }
  });
  const policy = { maxSteps: 4 };
  const first = await (await env.chat(policy)).text();
  assert.match(first, /repeat_limit/);
  assert.equal(env.backend.length, 2);
  const second = await (await env.chat(policy)).text();
  assert.match(second, /Refresh checked/);
  assert.equal(env.backend.length, 4);
  assert.ok(env.backend.every((path) => !path.includes("refresh")));
});

void test("real SSE: unavailable data coalesces only within a step and a later query can recover", async (t) => {
  let reads = 0;
  const query: Call = ["list_nodes", {}];
  const env = await fixture(
    t,
    (step, request) => {
      switch (step) {
        case 1:
          return [query, query];
        case 2:
          assert.equal(reads, 1);
          assert.match(JSON.stringify(request.messages), /unavailable/);
          return [query];
        case 3:
          assert.equal(reads, 2);
          assert.match(JSON.stringify(request.messages), /recovered-node/);
          return [query];
        case 4:
          assert.match(JSON.stringify(request.messages), /reused/);
          return [["list_nodes", { refresh: true }]];
        default:
          assertNoTools(request);
          return "Recovered from an unavailable result";
      }
    },
    {
      toolReply: () =>
        ++reads === 1
          ? { status: "unavailable" }
          : { items: [{ name: "recovered-node" }], truncated: true },
    },
  );
  const stream = await (await env.chat()).text();
  assert.match(stream, /Recovered from an unavailable result/);
  assert.match(stream, /repeat_limit/);
  assert.equal(env.backend.length, 2);
});

void test("large page keeps its pagination and reports omitted items separately", () => {
  const page = {
    page: 2,
    pageSize: 20,
    total: 137,
    hasMore: true,
    source: "Crater jobs",
    observedAt: "2026-12-06T08:00:00Z",
  };
  const items = Array.from({ length: page.pageSize }, (_, index) => ({
    name: `job-${String(index)}`,
    details: "样".repeat(1_000),
  }));
  const bounded = boundToolEvidence({ ...page, items });
  assert.equal(bounded.dataAvailability, "partial");
  const evidence = bounded.data as Record<string, unknown>;
  for (const [name, value] of Object.entries(page))
    assert.equal(evidence[name], value, name);
  assert.ok(Array.isArray(evidence.items));
  assert.ok(evidence.items.length > 0);
  assert.deepEqual(evidence.items, items.slice(0, evidence.items.length));
  assert.equal(evidence.originalItemCount, items.length);
  assert.equal(evidence.retainedItemCount, evidence.items.length);
  assert.equal(evidence.omittedItemCount, items.length - evidence.items.length);
  assert.ok(Buffer.byteLength(JSON.stringify(evidence)) <= 48 * 1_024 - 512);

  const omitted = boundToolEvidence({ ...page, items: ["样".repeat(20_000)] });
  assert.equal(omitted.dataAvailability, "unavailable");
  assert.deepEqual(omitted.data, {
    ...page,
    items: [],
    originalItemCount: 1,
    retainedItemCount: 0,
    omittedItemCount: 1,
    truncated: true,
    notice:
      "Some records were omitted. Narrow the query or request a smaller page to recover details.",
  });
});
