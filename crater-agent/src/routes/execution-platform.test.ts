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
import type { UIMessage } from "ai";
import { pageContextSchema } from "../page-context.js";
import { fixture, runId } from "./execution-control-fixture.js";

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
          /本人下载清单时.*scope=mine.*只汇总本人任务/,
        );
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
