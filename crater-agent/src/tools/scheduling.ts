import type { ToolSet } from "ai";
import { z } from "zod";
import {
  pageSchema,
  resourceNameSchema,
  queryPath,
  requestResources,
  jobResourcesPath,
} from "./query.js";
import type { ToolExecutor } from "./executor.js";

export function createSchedulingTools(executor: ToolExecutor): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    get_job_scheduling_diagnosis: read("get_job_scheduling_diagnosis", {
      description:
        "Read the current scheduling-resource estimate for an authorized Pending Crater job. The result is a point-in-time estimate, not the scheduler's final decision.",
      inputSchema: z.object({ jobName: resourceNameSchema }),
      path: ({ jobName }) =>
        `/api/agent/jobs/${encodeURIComponent(jobName)}/scheduling-diagnosis`,
    }),
    get_account_queue: read("get_account_queue", {
      description:
        "Read the signed session's active-account queue using the Portal stages: Init and Pending are waiting for admission, Inqueue is admitted, and Starting is outside the queue. Use mine=true for the signed-in user's queue, including follow-ups such as '只看我的呢'. Keep that scope for related job details and subsequent pages. The backend determines the account and user. The counts cover the selected scope. Leave limit at zero for counts only, request a positive limit for a page of job details, or supply an exact jobName. Report the displayed range when details are limited. Reasons are recent cached warnings when available. observedAt is the queue snapshot time.",
      inputSchema: z.strictObject({
        page: pageSchema.page,
        limit: z.int().min(0).max(20).default(0),
        mine: z.boolean().default(false),
        jobName: resourceNameSchema.optional(),
      }),
      path: ({ jobName, mine, page, limit }) =>
        queryPath("account-queue", {
          mine,
          jobName,
          page: jobName || limit === 0 ? 1 : page,
          limit: jobName ? 1 : limit,
        }),
    }),
    get_resource_quota: read("get_resource_quota", {
      description:
        "Read queue resource quota, resource requests counted against it and remaining quota for the signed-in user and active account. Disabled or unspecified quota does not establish physical availability.",
      inputSchema: z.object({}),
      path: () => queryPath("resource-quota", {}),
    }),
    check_job_admission: read("check_job_admission", {
      description:
        "Read-only precheck for the active account. Supply an exact existing job name to check its saved task replicas and node constraints using Crater admission, or aggregate Kubernetes resource requests across all proposed replicas. Reads submission restrictions, billing and current quota. Allocatable-node fit does not guarantee scheduler placement. Set interactive only for interactive job limits.",
      inputSchema: z.object({
        jobName: resourceNameSchema.optional(),
        resources: requestResources.optional(),
        interactive: z.boolean().default(false),
      }),
      path: ({ jobName, resources, interactive }) =>
        jobResourcesPath("job-admission", resources ?? {}, {
          ...(jobName ? { jobName } : {}),
          interactive: String(interactive),
        }),
    }),
  };
}
