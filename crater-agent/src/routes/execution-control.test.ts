import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer, type ServerResponse } from "node:http";
import { test, type TestContext } from "node:test";
import type { UIMessage } from "ai";
import { setTimeout as delay } from "node:timers/promises";

import {
  compatibilityExecutionPolicy,
  type ExecutionPolicy,
} from "../agent/execution-policy.js";
import { createChatRoutes } from "./chat.js";
import { pageContextSchema } from "../page-context.js";
import type { ModelMetadata } from "../prompts/model-metadata.js";
import { boundToolEvidence } from "../tools/result.js";

interface ModelRequest {
  tools?: unknown[];
  tool_choice?: unknown;
  messages: { role: string; content: unknown }[];
}
type Call = [string, Record<string, unknown>];
const internalToken = "isolated-test-internal-token-value";
const runId = "d351c5d6-7c0e-4188-bcfb-c649637bb6b2";

function emitModel(
  response: ServerResponse,
  reply: string | Call[],
  opening: object[] = [],
) {
  response.setHeader("Content-Type", "text/event-stream");
  const write = (delta: object, finish_reason: string | null) =>
    response.write(
      `data: ${JSON.stringify({ choices: [{ index: 0, delta, finish_reason }] })}\n\n`,
    );
  for (const delta of opening) write(delta, null);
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
  const completions: { status: string; message?: UIMessage; error?: string }[] =
    [];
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
  const chat = (
    policy: Partial<ExecutionPolicy> = {},
    signal?: AbortSignal,
    messages: UIMessage[] = [
      {
        id: "q",
        role: "user",
        parts: [{ type: "text", text: "Read resources" }],
      },
    ],
  ) =>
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
        messages,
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

void test("public reasoning uses typed summaries and native boundaries while private parts stay off the UI and history", async (t) => {
  const env = await fixture(t, (step, request, response) => {
    if (step === 1) {
      const summary = (text: string) => ({
        reasoning_details: [{ type: "reasoning.summary", summary: text }],
      });
      emitModel(
        response,
        [["get_platform_info", {}]],
        [
          { reasoning_content: "RAW_PRIVATE_REASONING_FIXTURE" },
          {
            reasoning_details: [
              { type: "reasoning.encrypted", data: "ENCRYPTED_FIXTURE" },
            ],
          },
          summary("I identified the current platform settings. "),
          summary("Authorization: Bear"),
          summary("er PRIVATE_CREDENTIAL_FIXTURE. "),
          summary("I will check the running version."),
        ],
      );
      return;
    }
    assert.doesNotMatch(
      JSON.stringify(request.messages),
      /I identified the current platform/,
    );
    return "The version was checked.";
  });
  const wire = await (await env.chat()).text();
  assert.match(wire, /I identified the current platform settings/);
  assert.match(wire, /I will check the running version/);
  assert.doesNotMatch(
    wire,
    /RAW_PRIVATE_REASONING_FIXTURE|ENCRYPTED_FIXTURE|PRIVATE_CREDENTIAL_FIXTURE/,
  );
  assert.ok(
    wire.indexOf('"type":"reasoning-end"') <
      wire.indexOf('"type":"tool-input-available"'),
  );
  assert.ok(
    wire.indexOf('"type":"tool-output-available"') <
      wire.lastIndexOf('"type":"text-start"'),
  );
  const message = env.completions[0]?.message;
  assert.ok(message);
  assert.equal(
    message.parts.filter(({ type }) => type === "reasoning").length,
    1,
  );
  assert.match(
    JSON.stringify(message),
    /"reasoningDisplay":true,"durationMs":\d+/,
  );
  assert.doesNotMatch(
    JSON.stringify(message),
    /RAW_PRIVATE_REASONING_FIXTURE|ENCRYPTED_FIXTURE|PRIVATE_CREDENTIAL_FIXTURE/,
  );
  const followup = await env.chat({}, undefined, [
    {
      id: "q",
      role: "user",
      parts: [{ type: "text", text: "Read resources" }],
    },
    message,
    { id: "q2", role: "user", parts: [{ type: "text", text: "Thanks" }] },
  ]);
  assert.doesNotMatch(await followup.text(), /reasoning-start|reasoning-delta/);
});

void test("rate limits preserve a safe failure and suggest personal settings for the platform model", async (t) => {
  for (const source of ["platform", "personal"] as const) {
    const env = await fixture(
      t,
      (_step, _request, response) => {
        response.writeHead(429, { "Content-Type": "application/json" });
        response.end('{"error":{"message":"PRIVATE_UPSTREAM_ERROR"}}');
        return undefined;
      },
      {
        modelMetadata: {
          source,
          degraded: false,
          modalities: ["text"],
          toolSupport: "available",
        },
      },
    );
    const wire = await (await env.chat()).text();
    assert.match(wire, /模型请求已达并发或频率上限/);
    assert.doesNotMatch(wire, /PRIVATE_UPSTREAM_ERROR/);
    const completion = env.completions[0];
    assert.ok(completion);
    assert.equal(completion.status, "failed");
    const failure = completion.error ?? "";
    assert.match(failure, /模型请求已达并发或频率上限/);
    assert.equal(wire.includes("个人 LLM 配置"), source === "platform");
    assert.equal(failure.includes("个人 LLM 配置"), source === "platform");
  }
});

void test("dataset download follow-up fetches the same public task again", async (t) => {
  const name = "vidore/esg_reports_v2";
  const path = "public/Datasets/" + name;
  const history: UIMessage[] = [];
  const questions = [
    "无法下载" + name,
    path + " 现在启动了 还是无法下载",
    "现在进度有变化吗？",
  ];
  const snapshots = [
    { observedAt: "2026-12-07T04:15:00Z", downloadedBytes: 25 },
    { observedAt: "2026-12-07T05:00:00Z", downloadedBytes: 25 },
    { observedAt: "2026-12-07T05:01:00Z", downloadedBytes: 64 },
  ];
  let downloadReads = 0;
  const env = await fixture(
    t,
    (step, request) => {
      const turn = Math.floor((step - 1) / 2);
      if (step % 2 === 1) {
        const system = request.messages.find(({ role }) => role === "system");
        assert.match(
          JSON.stringify(system),
          /scope=visible.*下载排查不调用训练作业工具/,
        );
        assert.equal(
          request.messages.findLast(({ role }) => role === "user")?.content,
          questions[turn],
        );
        if (step === 1)
          return [
            [
              "list_download_tasks",
              { category: "dataset", search: path, scope: "visible" },
            ],
            ["list_datasets", { search: name }],
          ];
        assert.ok(
          request.messages.some(
            ({ role, content }) =>
              role === "assistant" &&
              typeof content === "string" &&
              content.includes('"id":101'),
          ),
        );
        return [["list_download_tasks", { id: 101, scope: "visible" }]];
      }
      const outputs = request.messages.filter(({ role }) => role === "tool");
      const task = outputs
        .map(({ content }) => String(content))
        .find((content) => content.includes(name));
      assert.ok(task);
      const snapshot = snapshots[turn];
      assert.ok(snapshot);
      assert.ok(task.includes(snapshot.observedAt));
      assert.ok(
        task.includes(`"downloadedBytes":${String(snapshot.downloadedBytes)}`),
      );
      return `同一下载任务已记录 ${String(snapshot.downloadedBytes)} 字节。`;
    },
    {
      toolReply: (request) => {
        const url = new URL(request, "http://localhost");
        if (!url.pathname.endsWith("/download-tasks")) return { items: [] };
        const snapshot = snapshots[downloadReads++];
        assert.ok(snapshot);
        return {
          observedAt: snapshot.observedAt,
          items: [
            {
              id: 101,
              name,
              relation: "none",
              status: "Downloading",
              downloadedBytes: snapshot.downloadedBytes,
              sizeBytes: 100,
            },
          ],
          page: 1,
          hasMore: false,
        };
      },
    },
  );
  for (const [index, question] of questions.entries()) {
    history.push({
      id: "download-q-" + String(index),
      role: "user",
      parts: [{ type: "text", text: question }],
    });
    const stream = await (await env.chat({}, undefined, history)).text();
    const completion = env.completions[index];
    assert.equal(completion?.status, "completed");
    assert.ok(completion.message);
    assert.match(stream, index === 2 ? /64 字节/ : /25 字节/);
    history.push({ ...completion.message, metadata: { agentAccountId: 17 } });
  }
  const requests = env.backend.map(
    (request) => new URL(request, "http://localhost"),
  );
  const downloads = requests.filter(({ pathname }) =>
    pathname.endsWith("/download-tasks"),
  );
  assert.equal(downloads.length, 3);
  assert.equal(downloads[0]?.searchParams.get("search"), path);
  assert.equal(downloads[1]?.searchParams.get("id"), "101");
  assert.equal(downloads[2]?.searchParams.get("id"), "101");
  assert.ok(
    downloads.every(
      ({ searchParams }) => searchParams.get("scope") === "visible",
    ),
  );
  assert.equal(
    requests.filter(({ pathname }) => pathname.endsWith("/datasets")).length,
    1,
  );
  assert.ok(requests.every(({ pathname }) => !pathname.includes("/jobs")));
});

void test("account queue: three turns keep the signed personal scope for details", async (t) => {
  const questions = [
    "当前账户排队情况",
    "只看我的呢",
    "列出这些作业和等待原因",
  ];
  const history: UIMessage[] = [];
  const env = await fixture(
    t,
    (step, request) => {
      if (step % 2 === 1) {
        const system = request.messages.find(({ role }) => role === "system");
        assert.match(JSON.stringify(system), /只看我的呢.*mine=true/);
        assert.match(JSON.stringify(system), /仅切换概况范围.*使用 limit=0/);
        const question = request.messages.findLast(
          ({ role }) => role === "user",
        );
        assert.equal(question?.content, questions[(step - 1) / 2]);
        if (step === 5) {
          const previousEvidence = request.messages.findLast(
            ({ role, content }) =>
              role === "assistant" &&
              typeof content === "string" &&
              content.includes("tool-get_account_queue"),
          );
          assert.ok(typeof previousEvidence?.content === "string");
          assert.match(previousEvidence.content, /"mine":true/);
        }
        return [
          ["get_account_queue", { mine: step > 1, limit: step === 5 ? 1 : 0 }],
        ];
      }
      const response = request.messages.findLast(({ role }) => role === "tool");
      assert.ok(typeof response?.content === "string");
      const { data } = JSON.parse(response.content) as {
        data: ReturnType<typeof queueReply>;
      };
      const prefix = data.mine ? "本人队列" : "当前账户";
      const counts =
        prefix +
        "待入队 " +
        String(data.pending) +
        " 个，已入队 " +
        String(data.admitted) +
        " 个。";
      const job = data.jobs[0];
      if (!job) return counts;
      assert.equal(data.detailsLimited, true);
      assert.equal(job.reason, "QueueQuotaExceeded");
      return (
        counts +
        "第 1 页展示 1 条，" +
        job.jobName +
        " 的近期记录显示个人可用配额不足。"
      );
    },
    { toolReply: queueReply },
  );

  for (const [index, question] of questions.entries()) {
    history.push({
      id: "queue-question-" + String(index),
      role: "user",
      parts: [{ type: "text", text: question }],
    });
    const stream = await (await env.chat({}, undefined, history)).text();
    const completion = env.completions[index];
    assert.ok(completion);
    assert.equal(completion.status, "completed");
    const message = completion.message;
    assert.ok(message);
    assert.match(stream, /待入队 [13] 个，已入队 [12] 个/);
    if (index === 2) {
      assert.match(stream, /第 1 页展示 1 条/);
      assert.match(stream, /近期记录显示个人可用配额不足/);
    }
    history.push({ ...message, metadata: { agentAccountId: 17 } });
  }
  assert.deepEqual(env.backend, [
    "/api/agent/account-queue?mine=false&page=1&limit=0",
    "/api/agent/account-queue?mine=true&page=1&limit=0",
    "/api/agent/account-queue?mine=true&page=1&limit=1",
  ]);
});

function queueReply(path: string) {
  const params = new URL(path, "http://test.invalid").searchParams;
  const mine = params.get("mine") === "true";
  const pageSize = Number(params.get("limit"));
  assert.equal(params.has("accountId"), false);
  assert.equal(params.has("userId"), false);
  return {
    accountId: 17,
    mine,
    pending: mine ? 1 : 3,
    admitted: mine ? 1 : 2,
    observedAt: "2026-01-02T03:00:00Z",
    page: 1,
    pageSize,
    hasMore: pageSize > 0,
    detailsLimited: pageSize > 0,
    reasonsAvailable: true,
    jobs:
      pageSize > 0
        ? [
            {
              jobName: "my-pending",
              phase: "Pending",
              waitSeconds: 30,
              requests: { cpu: "1" },
              reason: "QueueQuotaExceeded",
            },
          ]
        : [],
  };
}

void test("account queue: failed read is explained and a read without final text fails the Run", async (t) => {
  const failed = await fixture(
    t,
    (step, request) => {
      if (step === 1) return [["get_account_queue", {}]];
      const evidence = request.messages.findLast(({ role }) => role === "tool");
      assert.match(JSON.stringify(evidence), /query_unavailable/);
      return "暂时无法读取当前账户队列。";
    },
    { failPath: "/account-queue" },
  );
  const explanation = await (await failed.chat()).text();
  assert.match(explanation, /暂时无法读取当前账户队列/);
  assert.doesNotMatch(explanation, /private upstream details/);
  assert.equal(failed.completions[0]?.status, "completed");

  const missing = await fixture(
    t,
    (step) => (step === 1 ? [["get_account_queue", {}]] : ""),
    { toolReply: queueReply },
  );
  const stream = await (await missing.chat()).text();
  assert.match(stream, /已取得查询结果，但未生成最终答复/);
  assert.equal(missing.completions[0]?.status, "failed");
});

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

void test("form metadata is optional and accepts bounded help, defaults, and option states", () => {
  const field = {
    path: "worker.resource.cpu",
    label: "Worker CPU",
    valueType: "number",
  };
  const form = {
    instanceId: runId,
    capabilityId: "job.pytorch-ddp",
    schemaVersion: 1,
    title: "DDP",
    fields: [field],
    currentValues: { [field.path]: 4 },
  };
  const parse = (nextForm: unknown) =>
    pageContextSchema.safeParse({
      route: "/portal/jobs/new/pytorch-ddp-job",
      title: "DDP",
      prompt: "Explain the job form",
      action: "assist-form",
      form: nextForm,
    });
  assert.ok(parse(form).success);
  const details = {
    ...field,
    usageGuide: "One worker's CPU request",
    constraints: { minimum: 0, integer: true, unit: "cores" },
    examples: ["4"],
    dependencies: "Multiply by replicas",
  };
  const enhanced = {
    ...form,
    fields: [details],
    defaultValuePaths: [field.path],
    options: { [field.path]: { status: "error", items: [], total: 0 } },
  };
  const parsed = parse(enhanced);
  assert.ok(parsed.success);
  assert.ok(parsed.data.form);
  assert.deepEqual(parsed.data.form.fields[0], details);
  assert.deepEqual(parsed.data.form.defaultValuePaths, [field.path]);
  assert.equal(parsed.data.form.options?.[field.path]?.status, "error");
  assert.equal(
    parse({ ...enhanced, defaultValuePaths: ["other"] }).success,
    false,
  );
  assert.equal(
    parse({
      ...enhanced,
      fields: [{ ...details, usageGuide: "😀".repeat(257) }],
    }).success,
    false,
  );
  assert.equal(
    parse({
      ...enhanced,
      options: { [field.path]: { status: "loading", items: [], total: 5 } },
    }).success,
    false,
  );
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
  const wire = await (await env.chat()).text();
  assert.match(wire, /using crater-test-model/);
  assert.match(wire, /"messageMetadata":\{"modelSource":"backup"\}/);
  assert.deepEqual(env.backend, []);
});
