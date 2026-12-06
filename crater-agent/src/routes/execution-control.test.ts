import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer, type ServerResponse } from "node:http";
import { test, type TestContext } from "node:test";
import { setTimeout as delay } from "node:timers/promises";

import {
  compatibilityExecutionPolicy,
  type ExecutionPolicy,
} from "../agent/execution-policy.js";
import { createChatRoutes } from "./chat.js";
import type { ModelMetadata } from "../prompts/model-metadata.js";

interface ModelRequest {
  tools?: unknown[];
  tool_choice?: unknown;
  messages: { role: string; content: unknown }[];
}
type Call = [string, Record<string, unknown>];
const internalToken = "isolated-test-internal-token-value";
const runId = "d351c5d6-7c0e-4188-bcfb-c649637bb6b2";

function emitModel(response: ServerResponse, reply: string | Call[]) {
  response.setHeader("Content-Type", "text/event-stream");
  const write = (delta: object, finish_reason: string | null) =>
    response.write(
      `data: ${JSON.stringify({ choices: [{ index: 0, delta, finish_reason }] })}\n\n`,
    );
  if (typeof reply === "string") {
    if (reply) write({ content: reply }, null);
  } else {
    write(
      {
        tool_calls: reply.map(([name, input], index) => ({
          index,
          id: `call-${String(response.getHeader("X-Test-Step"))}-${String(index)}`,
          type: "function",
          function: { name, arguments: JSON.stringify(input) },
        })),
      },
      null,
    );
  }
  write({}, typeof reply === "string" ? "stop" : "tool_calls");
  response.end("data: [DONE]\n\n");
}

async function fixture(
  t: TestContext,
  model: (
    step: number,
    request: ModelRequest,
    response: ServerResponse,
  ) => string | Call[] | undefined,
  options: {
    toolDelay?: number;
    failPath?: string;
    toolReply?: (path: string) => unknown;
    modelMetadata?: ModelMetadata;
  } = {},
) {
  const requests: ModelRequest[] = [];
  const backend: string[] = [];
  const completions: { status: string; message?: unknown }[] = [];
  let peak = 0;
  let active = 0;
  let disconnected = 0;
  let notifyBackendStart: () => void = () => undefined;
  const firstBackendStart = new Promise<void>((resolve) => {
    notifyBackendStart = resolve;
  });
  const server = createServer((request, response) => {
    void (async () => {
      const path = request.url ?? "";
      if (
        path.endsWith("/llm/chat/completions") ||
        path.endsWith("/complete")
      ) {
        const buffers: Buffer[] = [];
        for await (const chunk of request)
          buffers.push(Buffer.from(chunk as Uint8Array));
        const raw = Buffer.concat(buffers).toString("utf8");
        if (path.endsWith("/complete")) {
          completions.push(JSON.parse(raw) as (typeof completions)[number]);
          response.end('{"code":0}');
          return;
        }
        const message = JSON.parse(raw) as ModelRequest;
        requests.push(message);
        response.setHeader("X-Test-Step", requests.length);
        const reply = model(requests.length, message, response);
        if (reply !== undefined) emitModel(response, reply);
        return;
      }
      backend.push(path);
      assert.equal(request.headers["x-crater-agent-context"], "signed-fixture");
      active++;
      peak = Math.max(active, peak);
      notifyBackendStart();
      response.once("close", () => {
        if (!response.writableEnded) disconnected++;
      });
      try {
        await delay(options.toolDelay ?? 5);
        if (path.includes(options.failPath ?? "/impossible")) {
          response.writeHead(503).end('{"error":"private upstream details"}');
        } else {
          response.setHeader("Content-Type", "application/json");
          response.end(
            JSON.stringify({
              code: 0,
              data: options.toolReply?.(path) ?? { marker: "verified", path },
            }),
          );
        }
      } finally {
        active--;
      }
    })().catch((error: unknown) => {
      t.diagnostic(String(error));
      response.writeHead(500).end();
    });
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  const address = server.address();
  assert.ok(address && typeof address !== "string");
  const routes = createChatRoutes({
    port: 8000,
    backendInternalURL: `http://127.0.0.1:${String(address.port)}`,
    internalToken,
  });
  const chat = (policy: Partial<ExecutionPolicy> = {}, signal?: AbortSignal) =>
    routes.request("/chat", {
      method: "POST",
      headers: {
        Authorization: `Bearer ${internalToken}`,
        "X-Crater-Agent-Context": "signed-fixture",
        "Content-Type": "application/json",
      },
      ...(signal && { signal }),
      body: JSON.stringify({
        runId,
        accountId: 17,
        modelMetadata: options.modelMetadata,
        messages: [
          {
            id: "q",
            role: "user",
            parts: [{ type: "text", text: "Read resources" }],
          },
        ],
        executionPolicy: { ...compatibilityExecutionPolicy, ...policy },
      }),
    });
  return {
    chat,
    requests,
    backend,
    completions,
    firstBackendStart,
    get peak() {
      return peak;
    },
    get disconnected() {
      return disconnected;
    },
  };
}

function assertNoTools(request: ModelRequest | undefined) {
  assert.ok(request);
  assert.ok(!request.tools?.length);
  assert.ok(
    request.tool_choice === "none" || request.tool_choice === undefined,
  );
}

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

void test("real SSE: final slot has no tools and empty forced summary persists as failed", async (t) => {
  const env = await fixture(t, (step, request) => {
    if (step === 1) return [["list_nodes", {}]];
    assertNoTools(request);
    return "";
  });
  const text = await (await env.chat({ maxSteps: 2 })).text();
  assert.match(text, /"type":"error"/);
  assert.equal(env.completions[0]?.status, "failed");
  assert.equal(env.requests.length, 2);
});

void test("real SSE: a regular answer finishes immediately and invalid policy makes no requests", async (t) => {
  const env = await fixture(t, () => "An immediate answer");
  const invalid = await env.chat({
    maxToolCalls: 1,
    maxConcurrentToolCalls: 2,
  });
  assert.equal(invalid.status, 400);
  assert.equal(env.requests.length, 0);
  const text = await (await env.chat()).text();
  assert.match(text, /An immediate answer/);
  assert.equal(env.requests.length, 1);
  assert.equal(env.completions[0]?.status, "completed");
});

void test("real SSE: cancel a busy Run and drop its pending tools before dispatch", async (t) => {
  const env = await fixture(
    t,
    () => [
      ["get_node_health", { nodeName: "a" }],
      ["get_node_health", { nodeName: "b" }],
      ["get_node_health", { nodeName: "c" }],
    ],
    { toolDelay: 300 },
  );
  const controller = new AbortController();
  const response = await env.chat(
    { maxConcurrentToolCalls: 1 },
    controller.signal,
  );
  const read = response.text();
  await env.firstBackendStart;
  controller.abort();
  await read;
  assert.equal(env.backend.length, 1);
  assert.equal(env.requests.length, 1);
  assert.equal(env.completions[0]?.status, "canceled");
  for (let attempt = 0; attempt < 20 && env.disconnected === 0; attempt++)
    await delay(10);
  assert.equal(env.disconnected, 1);
});

void test(
  "real SSE: timed-out planning request leaves one tool-free attempt",
  { timeout: 10_000 },
  async (t) => {
    const env = await fixture(t, (step, request, response) => {
      if (step === 1) return [["list_nodes", {}]];
      if (step === 2) {
        response.setHeader("Content-Type", "text/event-stream");
        response.flushHeaders();
        return undefined;
      }
      assertNoTools(request);
      assert.match(JSON.stringify(request.messages), /verified/);
      return "Recovered summary";
    });
    const text = await (await env.chat({ stepTimeoutSeconds: 5 })).text();
    assert.match(text, /Recovered summary/);
    assert.equal(env.requests.length, 3);
    assert.equal(env.backend.length, 1);
    assert.equal(env.completions[0]?.status, "completed");
  },
);

void test("real SSE: diagnose distinct failing workers before combining logs, events, and metrics", async (t) => {
  const jobName = "distributed-job";
  const env = await fixture(
    t,
    (step, request) => {
      const evidence = JSON.stringify(request.messages);
      switch (step) {
        case 1:
          return [
            ["get_job_detail", { jobName }],
            ["list_job_pods", { jobName }],
          ];
        case 2:
          assert.match(evidence, /trainer-0/);
          assert.match(evidence, /trainer-1/);
          return [
            [
              "get_job_logs",
              {
                jobName,
                pod: "trainer-0",
                container: "train",
                previous: true,
                keyword: "CUDA",
                tailLines: 40,
              },
            ],
            [
              "get_job_logs",
              {
                jobName,
                pod: "trainer-1",
                container: "train",
                sinceSeconds: 90,
              },
            ],
            ["get_job_diagnostic_snapshot", { jobName }],
            ["get_job_resource_metrics", { jobName }],
          ];
        default:
          for (const indicator of [
            "gpu_out_of_memory",
            "nccl_failure",
            "OOMKilled",
            "memoryMiB",
          ]) {
            assert.match(evidence, new RegExp(indicator));
          }
          return "Confirmed container OOM in Kubernetes evidence. CUDA and NCCL logs came from different workers; NCCL root cause is unconfirmed.";
      }
    },
    {
      toolReply(path) {
        if (path.endsWith("/detail")) return { tasks: [{ replicas: 2 }] };
        if (path.endsWith("/pods"))
          return {
            items: [
              {
                name: "trainer-0",
                containers: [{ name: "train", restarts: 1 }],
              },
              {
                name: "trainer-1",
                containers: [{ name: "train", previousExitCode: 1 }],
              },
            ],
          };
        if (path.includes("/logs")) {
          const query = new URLSearchParams(path.split("?")[1]);
          return query.get("pod") === "trainer-0"
            ? {
                pod: "trainer-0",
                previous: true,
                findings: { gpu_out_of_memory: 1 },
              }
            : {
                pod: "trainer-1",
                previous: false,
                findings: { nccl_failure: 1 },
              };
        }
        if (path.endsWith("/diagnostic"))
          return { terminations: [{ reason: "OOMKilled" }] };
        return { profile: { memoryMiB: 6_400 } };
      },
    },
  );
  const stream = await (await env.chat()).text();
  assert.match(stream, /NCCL root cause is unconfirmed/);
  assert.equal(env.requests.length, 3);
  assert.equal(env.completions[0]?.status, "completed");
  assert.ok(
    env.backend.some(
      (path) =>
        path.includes("pod=trainer-0") &&
        path.includes("previous=true") &&
        path.includes("keyword=CUDA") &&
        path.includes("tailLines=40"),
    ),
  );
  assert.ok(
    env.backend.some(
      (path) =>
        path.includes("pod=trainer-1") && path.includes("sinceSeconds=90"),
    ),
  );
});

void test("real SSE: capability prompt carries backend model metadata without guessing the SDK alias", async (t) => {
  const env = await fixture(
    t,
    (_step, request) => {
      const context = JSON.stringify(request.messages);
      assert.match(context, /crater-test-model/);
      assert.match(context, /当前使用平台备用模型配置/);
      assert.match(context, /个人模型配置不完整/);
      assert.doesNotMatch(context, /crater-effective-model/);
      return "Crater-Agent is using crater-test-model from the backup configuration.";
    },
    {
      modelMetadata: {
        name: "crater-test-model",
        source: "backup",
        degraded: true,
        reason: "personal_config_incomplete",
        modalities: ["text"],
        toolSupport: "unverified",
      },
    },
  );
  assert.match(await (await env.chat()).text(), /using crater-test-model/);
  assert.deepEqual(env.backend, []);
});
