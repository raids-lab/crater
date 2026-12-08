import { tool } from "ai";
import { z } from "zod";

import type { ExecutionBudget } from "../agent/execution-budget.js";
import type { AgentConfig } from "../config.js";
import type { AgentIdentity } from "../page-context.js";
import type { ToolAccess } from "./access.js";
import { boundToolEvidence, type ToolEvidence } from "./result.js";

type SkipReason =
  | "call_limit"
  | "repeat_limit"
  | "logical_call_limit"
  | "query_deadline";

type FailureReason =
  | "query_timeout"
  | "permission_denied"
  | "invalid_query"
  | "query_unavailable";

type QueryResult =
  | ({ executionStatus: "executed" | "reused" } & ToolEvidence)
  | { executionStatus: "skipped"; reason: SkipReason }
  | { executionStatus: "failed"; reason: FailureReason };

export interface ReadToolMetadata {
  legacy?: boolean;
  identity?: AgentIdentity;
  account?: "user" | "all";
  feature?: keyof ToolAccess;
  timeoutMs?: number;
}

interface ReadDefinition<Shape extends z.ZodRawShape> {
  description: string;
  inputSchema: z.ZodObject<Shape>;
  path: (input: z.output<z.ZodObject<Shape>>) => string;
}

export function readTool<Shape extends z.ZodRawShape>({
  description,
  inputSchema,
  path,
  ...metadata
}: Omit<ReadDefinition<Shape>, "description"> &
  ReadToolMetadata & {
    description: string | ((identity: AgentIdentity) => string);
  }) {
  return {
    ...metadata,
    create: (executor: ToolExecutor, name: string, identity: AgentIdentity) =>
      executor.tool(name, {
        description:
          typeof description === "string" ? description : description(identity),
        inputSchema,
        path,
      }),
  };
}

interface QueryState {
  attempts: number;
  evidence?: ToolEvidence;
  lastRequest?: { step: number; result: Promise<QueryResult> };
}

export class ToolExecutor {
  private readonly queries = new Map<string, QueryState>();

  // An executor only serves the signed context and the Run that created it.
  constructor(
    private readonly config: AgentConfig,
    private readonly contextToken: string,
    private readonly budget: ExecutionBudget,
  ) {}

  tool<Shape extends z.ZodRawShape>(
    name: string,
    definition: ReadDefinition<Shape>,
  ) {
    // Parse the tool's own schema first so defaults are part of its canonical path.
    const schema = definition.inputSchema.extend({
      refresh: z
        .boolean()
        .optional()
        .describe(
          "Fetch again only for an explicitly requested refresh of live data or a necessary recheck after an observed change.",
        ),
    });
    return tool({
      description: definition.description,
      inputSchema: schema,
      execute: async (input, { abortSignal }) => {
        const { refresh, ...args } = input as Record<string, unknown>;
        return this.execute(
          name,
          definition.path(args as z.output<z.ZodObject<Shape>>),
          refresh === true,
          abortSignal,
        );
      },
    });
  }

  private async execute(
    name: string,
    path: string,
    refresh: boolean,
    executionSignal?: AbortSignal,
  ): Promise<QueryResult> {
    const budget = this.budget;
    budget.signal.throwIfAborted();
    executionSignal?.throwIfAborted();
    if (!budget.recordLogicalCall()) return this.skip("logical_call_limit");
    const remaining = budget.toolWindow();
    if (remaining === 0) return this.skip("query_deadline");
    const key = `${name}:${path}`;
    const state: QueryState = this.queries.get(key) ?? { attempts: 0 };
    this.queries.set(key, state);
    const step = budget.stepNumber;
    // Identical calls in the same SDK batch share a single request even if the
    // SDK starts a queued duplicate after the earlier request has settled.
    if (state.lastRequest?.step === step && step > 0) {
      const result = await state.lastRequest.result;
      budget.signal.throwIfAborted();
      return result.executionStatus === "executed"
        ? this.reuse(result)
        : result;
    }
    if (!refresh && state.evidence) return this.reuse(state.evidence);
    if (state.attempts >= budget.policy.maxRepeatedToolCalls)
      return this.skip("repeat_limit");
    if (!budget.claimExecution()) return this.skip("call_limit");
    state.attempts += 1;

    const signal = AbortSignal.any([
      budget.signal,
      ...(executionSignal ? [executionSignal] : []),
      AbortSignal.timeout(remaining),
    ]);
    const result = this.query(path, signal);
    state.lastRequest = { step, result };
    const output = await result;
    if (output.executionStatus === "executed") {
      const usable = output.dataAvailability !== "unavailable";
      if (usable) state.evidence = output;
      else delete state.evidence;
      budget.recordSuccess(usable);
    }
    return output;
  }

  private async query(path: string, signal: AbortSignal): Promise<QueryResult> {
    try {
      const response = await fetch(`${this.config.backendInternalURL}${path}`, {
        signal,
        headers: {
          Authorization: `Bearer ${this.config.internalToken}`,
          "X-Crater-Agent-Context": this.contextToken,
        },
      });
      if (!response.ok) {
        await response.body?.cancel();
        return {
          executionStatus: "failed",
          reason: responseReason(response.status),
        };
      }
      const payload = (await response.json()) as {
        code?: number;
        data?: unknown;
      } | null;
      signal.throwIfAborted();
      if (payload?.code !== 0 || payload.data === undefined) {
        return { executionStatus: "failed", reason: "query_unavailable" };
      }
      return {
        executionStatus: "executed",
        ...boundToolEvidence(payload.data),
      };
    } catch (error) {
      this.budget.signal.throwIfAborted();
      return {
        executionStatus: "failed",
        reason:
          error instanceof Error && error.name === "TimeoutError"
            ? "query_timeout"
            : "query_unavailable",
      };
    }
  }

  private skip(reason: SkipReason): QueryResult {
    this.budget.recordSkip();
    return { executionStatus: "skipped", reason };
  }

  private reuse({ dataAvailability, data }: ToolEvidence): QueryResult {
    this.budget.recordReuse();
    return { executionStatus: "reused", dataAvailability, data };
  }
}

function responseReason(status: number): FailureReason {
  if (status === 401 || status === 403) return "permission_denied";
  if (status === 400 || status === 404) return "invalid_query";
  return "query_unavailable";
}
