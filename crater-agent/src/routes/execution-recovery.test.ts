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
import { setTimeout as delay } from "node:timers/promises";
import {
  fixture,
  assertNoTools,
  emitModel,
} from "./execution-control-fixture.js";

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
