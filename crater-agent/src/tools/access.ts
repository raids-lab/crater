import { z } from "zod";

import type { AgentIdentity } from "../page-context.js";
import { adminReadTools, corePlatformReadTools } from "./names.js";

export const toolAccessSchema = z.object({
  activeAccount: z.boolean(),
  accountStatistics: z.boolean(),
  billing: z.boolean(),
  nodes: z.boolean(),
  monitoring: z.boolean(),
  storage: z.boolean(),
  fileMetadata: z.boolean(),
});

export type ToolAccess = z.infer<typeof toolAccessSchema>;

const gates: Record<string, keyof ToolAccess> = {
  get_account_queue: "activeAccount",
  get_resource_quota: "activeAccount",
  check_job_admission: "activeAccount",
  get_current_account: "activeAccount",
  get_account_resource_usage: "accountStatistics",
  get_billing_summary: "billing",
  get_billing_history: "billing",
  get_resource_prices: "billing",
  estimate_job_cost: "billing",
  list_nodes: "nodes",
  get_node_capacity: "nodes",
  get_cluster_capacity: "nodes",
  get_node_health: "nodes",
  get_gpu_utilization: "monitoring",
  get_storage_quota: "storage",
  list_storage_files: "fileMetadata",
  get_file_metadata: "fileMetadata",
};

const accountScoped = new Set<string>([
  "list_jobs",
  "get_job_diagnostic_snapshot",
  "get_job_diagnostic_snapshots",
  "get_job_scheduling_diagnosis",
  "get_job_detail",
  "list_job_pods",
  "get_job_resource_metrics",
  "get_job_logs",
  "list_models",
  "get_model_detail",
  "list_datasets",
  "get_dataset_detail",
  "list_images",
  "get_image_detail",
]);

const legacyUnavailable = new Set<string>(corePlatformReadTools);
const adminOnly = new Set<string>(adminReadTools);

export function resolveAccessibleTools(
  names: readonly string[],
  identity: AgentIdentity,
  access: ToolAccess | undefined,
  upgradedBackend: boolean,
) {
  return names.filter((name) => {
    if (adminOnly.has(name) && identity !== "admin") return false;
    if (!upgradedBackend && legacyUnavailable.has(name)) return false;
    if (!access) return true;
    if (
      identity !== "admin" &&
      !access.activeAccount &&
      accountScoped.has(name)
    )
      return false;
    if (
      (name === "get_billing_summary" || name === "get_billing_history") &&
      !access.activeAccount
    )
      return false;
    const feature = gates[name];
    return feature ? access[feature] : true;
  });
}
