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
import { once } from "node:events";
import { createServer, type ServerResponse } from "node:http";
import type { TestContext } from "node:test";
import type { UIMessage } from "ai";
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

export type Call = [string, Record<string, unknown>];

const internalToken = "isolated-test-internal-token-value";

export const runId = "d351c5d6-7c0e-4188-bcfb-c649637bb6b2";

export function emitModel(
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

export async function fixture(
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

export function assertNoTools(request: ModelRequest | undefined) {
  assert.ok(request);
  assert.ok(!request.tools?.length);
  assert.ok(
    request.tool_choice === "none" || request.tool_choice === undefined,
  );
}
