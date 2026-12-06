import { type ToolSet } from "ai";

import type { AgentConfig } from "../config.js";
import type { AgentIdentity, AgentPageContext } from "../page-context.js";
import { ExecutionBudget } from "../agent/execution-budget.js";
import { compatibilityExecutionPolicy } from "../agent/execution-policy.js";
import type { ToolAccess } from "./access.js";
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
import { createTensorboardTools } from "./tensorboard.js";
import { createActionTools } from "./actions.js";
export { boundToolResult } from "./result.js";

interface ReadToolMetadata {
  legacy?: boolean;
  identity?: AgentIdentity;
  account?: "user" | "all";
  feature?: keyof ToolAccess;
  timeoutMs?: number;
}

export const readToolMetadata = {
  list_jobs: { legacy: true, account: "user" },
  get_job_diagnostic_snapshot: { legacy: true, account: "user" },
  get_job_diagnostic_snapshots: {
    legacy: true,
    account: "user",
    timeoutMs: 60_000,
  },
  get_job_scheduling_diagnosis: { legacy: true, account: "user" },
  list_nodes: { legacy: true, feature: "nodes" },
  get_node_capacity: { legacy: true, feature: "nodes" },
  get_cluster_capacity: { legacy: true, feature: "nodes" },
  get_gpu_utilization: { feature: "monitoring", timeoutMs: 30_000 },
  get_job_resource_metrics: { account: "user", timeoutMs: 45_000 },
  get_job_logs: { account: "user" },
  get_account_queue: { feature: "activeAccount" },
  get_resource_quota: { feature: "activeAccount" },
  get_node_health: { feature: "nodes" },
  list_models: { account: "user" },
  list_datasets: { account: "user" },
  list_images: { account: "user" },
  get_storage_quota: { feature: "storage" },
  get_job_detail: { account: "user" },
  find_job_by_pod: { account: "user", feature: "podLookup" },
  list_job_pods: { account: "user" },
  check_job_admission: { feature: "activeAccount" },
  estimate_job_cost: { feature: "billing" },
  list_job_templates: {},
  get_job_template: {},
  get_model_detail: { account: "user" },
  get_dataset_detail: { account: "user" },
  get_image_detail: { account: "user" },
  list_download_tasks: {},
  list_storage_files: { feature: "fileMetadata" },
  get_file_metadata: { feature: "fileMetadata" },
  get_current_account: { feature: "activeAccount" },
  list_my_accounts: {},
  get_account_resource_usage: { feature: "accountStatistics" },
  get_billing_summary: { account: "all", feature: "billing" },
  get_resource_prices: { feature: "billing" },
  get_billing_history: { account: "all", feature: "billing" },
  get_platform_info: {},
  get_platform_policies: { feature: "platformPolicies", timeoutMs: 35_000 },
  list_approval_orders: {},
  get_approval_order: {},
  list_admin_accounts: { identity: "admin" },
  list_admin_users: { identity: "admin" },
  list_tensorboards: { identity: "user", feature: "tensorboard" },
  get_tensorboard_source_config: {
    identity: "user",
    feature: "tensorboard",
    account: "user",
  },
} satisfies Record<string, ReadToolMetadata>;

export type ReadToolName = keyof typeof readToolMetadata;
export const platformReadTools = Object.keys(
  readToolMetadata,
) as ReadToolName[];

export function getReadToolMetadata(
  name: string,
): ReadToolMetadata | undefined {
  return Object.hasOwn(readToolMetadata, name)
    ? readToolMetadata[name as ReadToolName]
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
  const registry: ToolSet = {
    ...createActionTools(
      identity,
      form,
      activeTools.includes("list_tensorboards"),
    ),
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
    ...createTensorboardTools(executor),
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
