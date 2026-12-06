import type { ToolSet } from "ai";
import { z } from "zod";
import {
  catalogSchema,
  queryPath,
  requestResources,
  jobResourcesPath,
} from "./query.js";
import type { ToolExecutor } from "./executor.js";

export function createBillingTools(executor: ToolExecutor): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    get_billing_summary: read("get_billing_summary", {
      description:
        "Read the signed-in user's current active-account free points, shared extra balance and issuance information. Disabled or unavailable billing is not a zero balance.",
      inputSchema: z.object({}),
      path: () => queryPath("billing-summary", {}),
    }),
    get_resource_prices: read("get_resource_prices", {
      description:
        "Read current resource prices in Crater points per hour per Kubernetes quantity unit. Filter by known resource name. For total predicted training cost use estimate_job_cost.",
      inputSchema: catalogSchema,
      path: (options) => queryPath("resource-prices", options),
    }),
    get_billing_history: read("get_billing_history", {
      description:
        "List billed job totals for the signed-in user in the active account, newest settlement first. This records per-job totals, not individual balance adjustments or deposits.",
      inputSchema: catalogSchema,
      path: (options) => queryPath("billing-history", options),
    }),
    estimate_job_cost: read("estimate_job_cost", {
      description:
        "Estimate the cost in Crater points using actual platform prices, free running time and billing rules. Supply total Kubernetes quantities across all replicas and expected running minutes, for example cpu=4, memory=16Gi and a known GPU resource key. Never invent prices or exchange rates.",
      inputSchema: z.object({
        resources: requestResources,
        runtimeMinutes: z.int().min(1).max(43_200),
      }),
      path: ({ resources, runtimeMinutes }) =>
        jobResourcesPath("job-cost", resources, {
          runtimeMinutes: String(runtimeMinutes),
        }),
    }),
  };
}
