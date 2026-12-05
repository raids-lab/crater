import { type ToolSet } from "ai";

import type { AgentConfig } from "../config.js";
import type { AgentIdentity, AgentPageContext } from "../page-context.js";
import { ExecutionBudget } from "../agent/execution-budget.js";
import { compatibilityExecutionPolicy } from "../agent/execution-policy.js";
import { ToolExecutor } from "./executor.js";
import { createJobsTools } from "./jobs.js";
import { createNodesTools } from "./nodes.js";
import { createMonitoringTools } from "./monitoring.js";
import { createSchedulingTools } from "./scheduling.js";
import { createTemplatesTools } from "./templates.js";
import { createModelsTools } from "./models.js";
import { createDatasetsTools } from "./datasets.js";
import { createImagesTools } from "./images.js";
import { createStorageTools } from "./storage.js";
import { createApprovalTools } from "./approvals.js";
import { createAccountsTools } from "./accounts.js";
import { createBillingTools } from "./billing.js";
import { createPlatformTools } from "./platform.js";
import { createActionTools } from "./actions.js";
export { boundToolResult } from "./result.js";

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
  const registry: ToolSet = {
    ...createActionTools(identity, form),
    ...createJobsTools(executor, identity),
    ...createNodesTools(executor),
    ...createMonitoringTools(executor),
    ...createSchedulingTools(executor),
    ...createTemplatesTools(executor),
    ...createModelsTools(executor),
    ...createDatasetsTools(executor),
    ...createImagesTools(executor),
    ...createStorageTools(executor),
    ...createAccountsTools(executor, identity),
    ...createApprovalTools(executor, identity),
    ...createBillingTools(executor),
    ...createPlatformTools(executor),
  };
  const selectedTools: ToolSet = {};
  for (const toolName of activeTools) {
    const selectedTool = registry[toolName];
    if (!selectedTool) {
      throw new Error(`Skill requested an unknown tool: ${toolName}`);
    }
    selectedTools[toolName] = selectedTool;
  }
  return selectedTools;
}
