import assert from "node:assert/strict";
import { test } from "node:test";
import { readFile } from "node:fs/promises";
import { z } from "zod";
import { convertToModelMessages, type ToolExecutionOptions } from "ai";

import { selectSkill } from "../skills/select.js";
import { pageContextSchema } from "../page-context.js";
import { boundToolResult, selectSkillTools } from "./registry.js";
import { formPatchesSchema } from "../form-patches.js";
import { boundRunCompletion } from "../routes/chat.js";
import { boundToolEvidence } from "./result.js";

void test("frontend, Go backend, and runtime use the same navigation form contract", async () => {
  const root = new URL("../../../", import.meta.url);
  const catalog = await readFile(
    new URL("../form-capabilities.json", import.meta.url),
    "utf8",
  );
  for (const path of [
    "frontend/src/components/agent/form-capabilities.json",
    "backend/internal/service/agent_form_capabilities.json",
  ]) {
    assert.equal(await readFile(new URL(path, root), "utf8"), catalog, path);
  }
});

const config = {
  port: 8000,
  backendInternalURL: "http://backend.invalid",
  internalToken: "test-token-not-a-real-secret-value",
};
const options: ToolExecutionOptions<unknown> = {
  toolCallId: "test",
  messages: [],
  context: undefined,
};

void test("job diagnosis keeps its object reference without enabling form assistance", () => {
  const skill = selectSkill("user", {
    route: "/portal/jobs/detail/example",
    action: "diagnose-job",
    title: "Diagnose job",
    prompt: "Explain the failure",
    resource: { kind: "job", jobName: "diagnostic-reference" },
    form: {
      instanceId: "9ed49cd2-c1be-4f55-8985-032cd72b4865",
      capabilityId: "job.jupyter",
      schemaVersion: 1,
      title: "Form",
      fields: [],
      currentValues: {},
    },
  });
  assert.equal(skill.id, "job-diagnosis");
  assert.match(skill.instructions, /diagnostic-reference/);
  assert.ok(skill.activeTools.includes("get_job_diagnostic_snapshot"));
  assert.ok(!skill.activeTools.includes("propose_form_patch"));
});

void test("job lists skip exact counts unless requested", async (t) => {
  const urls: string[] = [];
  t.mock.method(globalThis, "fetch", (input: string | URL | Request) => {
    urls.push(input instanceof Request ? input.url : input.toString());
    return Promise.resolve(
      Response.json({ code: 0, data: { items: [], hasMore: false } }),
    );
  });
  const tools = selectSkillTools(
    selectSkill("user").activeTools,
    config,
    "signed",
    "user",
  );
  const execute = tools.list_jobs?.execute;
  assert.ok(execute);
  await execute({ page: 1, pageSize: 5, includeTotal: false }, options);
  await execute({ page: 1, pageSize: 5, includeTotal: true }, options);
  assert.equal(urls.length, 2);
  const first = urls[0];
  const second = urls[1];
  assert.ok(first);
  assert.ok(second);
  assert.equal(new URL(first).searchParams.has("includeTotal"), false);
  assert.equal(new URL(second).searchParams.get("includeTotal"), "true");
  assert.equal(new URL(first).searchParams.get("scope"), "all");
  await execute({ page: 1, pageSize: 5, statuses: ["Failed"] }, options);
  const third = urls[2];
  assert.ok(third);
  assert.equal(new URL(third).searchParams.get("scope"), "all");
  await execute({ page: 1, pageSize: 5, scope: "active" }, options);
  const fourth = urls[3];
  assert.ok(fourth);
  assert.equal(new URL(fourth).searchParams.get("scope"), "active");
});

void test("account queue tool only accepts the signed scope options and bounded details", () => {
  const queue = selectSkillTools(
    selectSkill("user").activeTools,
    config,
    "signed-context",
    "user",
  ).get_account_queue;
  assert.ok(queue?.execute);
  const schema = queue.inputSchema as z.ZodType;
  assert.deepEqual(schema.parse({}), { mine: false, page: 1, limit: 0 });
  assert.deepEqual(
    schema.parse({ mine: true, page: 2, limit: 20, jobName: " queued-job " }),
    { mine: true, page: 2, limit: 20, jobName: "queued-job" },
  );
  for (const input of [
    { accountId: 42 },
    { userId: 42 },
    { mine: "true" },
    { page: 0 },
    { limit: -1 },
    { limit: 21 },
    { limit: 1.5 },
    { jobName: "" },
  ]) {
    assert.equal(schema.safeParse(input).success, false, JSON.stringify(input));
  }
});

void test("oversized queue details retain authoritative counts and pagination", () => {
  const snapshot = {
    accountId: 17,
    mine: true,
    pending: 34,
    admitted: 12,
    observedAt: "2026-01-02T03:00:00Z",
    page: 2,
    pageSize: 1,
    hasMore: true,
    detailsLimited: true,
    reasonsAvailable: false,
  };
  const evidence = boundToolEvidence({
    ...snapshot,
    jobs: [{ requests: { cpu: "1".repeat(50_000) } }],
  });
  assert.equal(evidence.dataAvailability, "partial");
  assert.partialDeepStrictEqual(evidence.data, {
    ...snapshot,
    jobs: [],
    truncated: true,
    retainedItemCount: 0,
    omittedItemCount: 1,
  });
});

void test("oversized node arrays keep whole items and disclose omitted records", () => {
  const nodes = Array.from({ length: 1_000 }, (_, index) => ({
    name: `node-${String(index)}`,
    capacity: { cpu: "128", example: "x".repeat(1_000) },
  }));
  const result = boundToolResult(nodes) as {
    items: unknown[];
    total: number;
    omitted: number;
    truncated: boolean;
  };
  assert.equal(result.truncated, true);
  assert.ok(result.items.length > 0);
  assert.equal(result.total, nodes.length);
  assert.equal(result.omitted + result.items.length, nodes.length);
  assert.deepEqual(result.items[0], nodes[0]);
  assert.ok(Buffer.byteLength(JSON.stringify(result)) < 48 * 1_024);
  assert.deepEqual(boundToolResult([{ name: "small" }]), [{ name: "small" }]);
  assert.equal(
    (boundToolResult({ huge: "x".repeat(100_000) }) as { truncated: boolean })
      .truncated,
    true,
  );
});

void test("all entry points share read tools; navigation stays role scoped", async () => {
  const user = selectSkill("user");
  const admin = selectSkill("admin");
  assert.deepEqual(
    admin.activeTools.filter(
      (name) => !["list_admin_accounts", "list_admin_users"].includes(name),
    ),
    user.activeTools.filter(
      (name) =>
        !["list_tensorboards", "get_tensorboard_source_config"].includes(name),
    ),
  );
  const context = pageContextSchema.parse({
    route: "/portal/jobs/new/jupyter-job",
    action: "assist-form",
    title: "Form",
    prompt: "Help",
    form: {
      instanceId: "9ed49cd2-c1be-4f55-8985-032cd72b4865",
      capabilityId: "job.jupyter",
      schemaVersion: 1,
      title: "Jupyter",
      fields: [{ path: "jobName", label: "Name", valueType: "string" }],
      currentValues: {},
    },
  });
  const form = selectSkill("user", context);
  for (const name of user.activeTools)
    assert.ok(form.activeTools.includes(name));
  assert.ok(form.activeTools.includes("navigate_to_page"));
  assert.ok(form.activeTools.includes("propose_form_patch"));
  const tools = selectSkillTools(admin.activeTools, config, "signed", "admin");
  const schema = tools.navigate_to_page?.inputSchema;
  assert.ok(schema && "safeParse" in schema);
  const parse = schema as {
    safeParse: (value: unknown) => { success: boolean };
  };
  assert.equal(
    parse.safeParse({
      path: "/portal/jobs/inter",
      label: "Jobs",
      reason: "Requested",
    }).success,
    false,
  );
  assert.equal(
    parse.safeParse({ path: "/admin/jobs", label: "Jobs", reason: "Requested" })
      .success,
    true,
  );
  const messages = await convertToModelMessages(
    [
      {
        role: "assistant",
        parts: [
          {
            type: "tool-navigate_to_page",
            toolCallId: "partial",
            state: "input-streaming",
          },
        ],
      },
    ],
    { ignoreIncompleteToolCalls: true },
  );
  assert.ok(!JSON.stringify(messages).includes("partial"));
});

void test("image builds keep navigation but never enable form patches, including old contexts", () => {
  for (const capabilityId of [
    "image.pip-apt",
    "image.dockerfile",
    "image.envd",
    "image.envd-raw",
  ]) {
    const skill = selectSkill("user", {
      route: "/portal/env/registry",
      action: "assist-form",
      title: "Build",
      prompt: "Fill this form",
      form: {
        instanceId: "9ed49cd2-c1be-4f55-8985-032cd72b4865",
        capabilityId,
        schemaVersion: 1,
        title: "Build",
        fields: [
          { path: "description", label: "Description", valueType: "string" },
        ],
        currentValues: {},
      },
    });
    assert.ok(!skill.activeTools.includes("propose_form_patch"));
    assert.ok(skill.activeTools.includes("navigate_to_page"));
    const tools = selectSkillTools(skill.activeTools, config, "signed", "user");
    const schema = tools.navigate_to_page?.inputSchema;
    assert.ok(schema instanceof z.ZodType);
    assert.equal(
      schema.safeParse({
        path: "/portal/env/registry",
        label: "Build list",
        reason: "Requested",
        assistForm: false,
      }).success,
      true,
    );
    assert.equal(
      schema.safeParse({
        path: "/portal/env/registry",
        label: "Build",
        reason: "Requested",
        assistForm: true,
        capabilityId,
      }).success,
      false,
    );
  }
});

void test("bounded batch queries preserve partial errors and stop on cancellation", async (t) => {
  const calls: string[] = [];
  const controller = new AbortController();
  t.mock.method(
    globalThis,
    "fetch",
    (input: string | URL | Request, init?: RequestInit) => {
      const url = input instanceof Request ? input.url : input.toString();
      calls.push(url);
      assert.equal(
        new Headers(init?.headers).get("X-Crater-Agent-Context"),
        "signed",
      );
      init?.signal?.throwIfAborted();
      return Promise.resolve(
        Response.json({
          code: 0,
          data: {
            status: "partial-error",
            requested: 2,
            succeeded: 1,
            failed: 1,
            results: [
              { jobName: "first", status: "success", data: {} },
              { jobName: "missing", status: "error", error: "not found" },
            ],
          },
        }),
      );
    },
  );
  const tools = selectSkillTools(
    selectSkill("user").activeTools,
    config,
    "signed",
    "user",
  );
  const execute = tools.get_job_diagnostic_snapshots?.execute;
  assert.ok(execute);
  const result: unknown = await execute(
    { jobNames: ["first", "first", "missing"] },
    options,
  );
  assert.equal(calls.length, 1);
  const firstCall = calls[0];
  assert.ok(firstCall);
  assert.deepEqual(new URL(firstCall).searchParams.getAll("jobName"), [
    "first",
    "missing",
  ]);
  assert.deepEqual((result as { data: { failed: number } }).data.failed, 1);
  calls.length = 0;
  controller.abort();
  await assert.rejects(async () => {
    await execute(
      { jobNames: ["cancel", "never"] },
      { ...options, abortSignal: controller.signal },
    );
  });
  assert.equal(calls.length, 0);
});

void test("large diagnostic batches retain every job and its main evidence in saved history", async () => {
  const batch = {
    status: "success",
    requested: 10,
    succeeded: 10,
    failed: 0,
    results: Array.from({ length: 10 }, (_, index) => ({
      jobName: `job-${String(index)}`,
      status: "success",
      data: {
        job: {
          jobName: `job-${String(index)}`,
          name: `demo-${String(index)}`,
          status: "Failed",
        },
        findings: [
          {
            code: "oom-killed",
            confidence: "confirmed",
            evidence: [`evidence-${String(index)}`],
          },
        ],
        events: Array.from({ length: 20 }, () => ({
          reason: "Warning",
          message: "中".repeat(500),
        })),
      },
    })),
  };
  const bounded = boundToolResult(batch) as typeof batch;
  assert.ok(Buffer.byteLength(JSON.stringify(bounded)) < 48 * 1024);
  assert.equal(bounded.results.length, 10);
  assert.equal(bounded.results[2]?.data.findings[0]?.evidence[0], "evidence-2");
  const completion = boundRunCompletion({
    status: "completed",
    message: {
      id: "batch",
      role: "assistant",
      parts: [
        {
          type: "tool-get_job_diagnostic_snapshots",
          toolCallId: "diagnostics",
          state: "output-available",
          input: { jobNames: batch.results.map((result) => result.jobName) },
          output: bounded,
        },
      ],
    },
  });
  assert.match(JSON.stringify(completion.message), /evidence-2/);
  assert.ok(completion.message);
  const followup = await convertToModelMessages([
    completion.message,
    {
      role: "user",
      parts: [{ type: "text", text: "Why did the third job fail?" }],
    },
  ]);
  assert.match(JSON.stringify(followup), /evidence-2/);
});

void test("both form proposal paths use the same field value contract", async () => {
  const fixtures = JSON.parse(
    await readFile(
      new URL("../form-patch-values.test.json", import.meta.url),
      "utf8",
    ),
  ) as { type: string; value: unknown; valid: boolean }[];
  for (const fixture of fixtures) {
    const form = pageContextSchema.parse({
      route: "/portal/jobs/new/jupyter-job",
      action: "assist-form",
      title: "Form",
      prompt: "Help",
      form: {
        instanceId: "9ed49cd2-c1be-4f55-8985-032cd72b4865",
        capabilityId: "job.jupyter",
        schemaVersion: 1,
        title: "Form",
        fields: [{ path: "field", label: "Field", valueType: fixture.type }],
        currentValues: {},
      },
    }).form;
    assert.ok(form);
    const patches = [
      { path: "field", value: fixture.value, reason: "Requested" },
    ];
    assert.equal(
      formPatchesSchema(form).safeParse(patches).success,
      fixture.valid,
      JSON.stringify(fixture),
    );
    const tools = selectSkillTools(
      ["propose_form_patch"],
      config,
      "signed",
      "user",
      form,
    );
    const schema = tools.propose_form_patch?.inputSchema;
    assert.ok(schema instanceof z.ZodType);
    assert.equal(
      schema.safeParse({
        instanceId: form.instanceId,
        capabilityId: form.capabilityId,
        schemaVersion: 1,
        summary: "Requested",
        patches,
      }).success,
      fixture.valid,
    );
  }
});
