import { type ToolSet } from "ai";

import type { AgentConfig } from "../config.js";
import type { AgentIdentity, AgentPageContext } from "../page-context.js";
import { ExecutionBudget } from "../agent/execution-budget.js";
import { compatibilityExecutionPolicy } from "../agent/execution-policy.js";
import { ToolExecutor, type ReadToolMetadata } from "./executor.js";
import { jobTools } from "./jobs.js";
import { nodeTools } from "./nodes.js";
import { monitoringTools } from "./monitoring.js";
import { schedulingTools } from "./scheduling.js";
import { templateTools } from "./templates.js";
import { modelTools } from "./models.js";
import { datasetTools } from "./datasets.js";
import { imageTools } from "./images.js";
import { storageTools } from "./storage.js";
import { approvalTools } from "./approvals.js";
import { accountTools } from "./accounts.js";
import { billingTools } from "./billing.js";
import { platformTools } from "./platform.js";
import { tensorboardTools } from "./tensorboard.js";
import { createActionTools } from "./actions.js";
export { boundToolResult } from "./result.js";

const readTools = {
  ...jobTools,
  ...nodeTools,
  ...monitoringTools,
  ...schedulingTools,
  ...templateTools,
  ...modelTools,
  ...datasetTools,
  ...imageTools,
  ...storageTools,
  ...approvalTools,
  ...accountTools,
  ...billingTools,
  ...platformTools,
  ...tensorboardTools,
};

type ReadToolName = keyof typeof readTools;
export const platformReadTools = Object.keys(readTools) as ReadToolName[];

export function getReadToolMetadata(
  name: string,
): ReadToolMetadata | undefined {
  return Object.hasOwn(readTools, name)
    ? readTools[name as ReadToolName]
    : undefined;
}

export function readToolTimeouts(names: readonly string[]) {
  const timeouts: Record<`${string}Ms`, number> = {};
  for (const name of names) {
    const timeout = getReadToolMetadata(name)?.timeoutMs;
    if (timeout) timeouts[`${name}Ms`] = timeout;
  }
  return timeouts;
}

export function selectSkillTools(
  activeTools: readonly string[],
  config: AgentConfig,
  contextToken: string,
  identity: AgentIdentity,
  form?: AgentPageContext["form"],
  budget = new ExecutionBudget(
    compatibilityExecutionPolicy,
    new AbortController().signal,
  ),
): ToolSet {
  const executor = new ToolExecutor(config, contextToken, budget);
  const actions = createActionTools(
    identity,
    form,
    activeTools.includes("list_tensorboards"),
  );
  const selectedTools: ToolSet = {};
  for (const name of activeTools) {
    const read = Object.hasOwn(readTools, name)
      ? readTools[name as ReadToolName]
      : undefined;
    if (read && (read.identity === undefined || read.identity === identity)) {
      selectedTools[name] = read.create(executor, name, identity);
      continue;
    }
    const action = Object.hasOwn(actions, name) ? actions[name] : undefined;
    if (!action)
      throw new Error("Skill requested an unavailable tool: " + name);
    selectedTools[name] = action;
  }
  return selectedTools;
}
