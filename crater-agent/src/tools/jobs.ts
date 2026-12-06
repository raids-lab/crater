import type { ToolSet } from "ai";
import { z } from "zod";
import type { AgentIdentity } from "../page-context.js";
import { resourceNameSchema, queryPath } from "./query.js";
import type { ToolExecutor } from "./executor.js";

const jobStatuses = [
  "Prequeue",
  "Pending",
  "Aborting",
  "Aborted",
  "Running",
  "Restarting",
  "Completing",
  "Completed",
  "Terminating",
  "Terminated",
  "Failed",
  "Deleted",
  "Freed",
  "Cancelled",
] as const;

export function createJobsTools(
  executor: ToolExecutor,
  identity: AgentIdentity,
): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    list_jobs: read("list_jobs", {
      description:
        identity === "admin"
          ? "List authorized Crater jobs across the platform, newest first, with bounded pagination and optional owner, status, or text filters. The username filter accepts an exact login username or a unique matching display/profile nickname (Chinese or English, case-insensitive for English nicknames); use the name the user actually supplied, never guess romanized usernames. A duplicate nickname requires the login username. Set pageSize to the user's requested limit. Only set includeTotal when the user asks for an exact historical count; omit it for ordinary lists."
          : "List the current user's Crater jobs in the active account, newest first, with bounded pagination and optional status or text filters. Set pageSize to the user's requested limit. Only set includeTotal when the user asks for an exact historical count; omit it for ordinary lists.",
      inputSchema: z.object({
        page: z.number().int().min(1).max(10_000).default(1),
        pageSize: z.number().int().min(1).max(50).default(20),
        includeTotal: z.boolean().default(false),
        search: z.string().trim().max(128).optional(),
        username: z.string().trim().min(1).max(64).optional(),
        statuses: z.array(z.enum(jobStatuses)).max(20).optional(),
        scope: z
          .enum(["active", "all"])
          .optional()
          .describe(
            "Use active for current/now jobs (all unfinished lifecycle phases). Use all for recently created jobs, history, or explicit terminal statuses. The default is all. A successful empty result is final for the requested filters.",
          ),
      }),
      path: ({
        page,
        pageSize,
        includeTotal,
        search,
        username,
        statuses,
        scope,
      }) => {
        const query = new URLSearchParams({
          page: String(page),
          pageSize: String(pageSize),
          scope: scope ?? "all",
        });
        if (includeTotal) query.set("includeTotal", "true");
        if (search) query.set("search", search);
        if (username) query.set("username", username);
        for (const status of [...new Set(statuses)].sort())
          query.append("status", status);
        return `/api/agent/jobs?${query.toString()}`;
      },
    }),
    get_job_diagnostic_snapshot: read("get_job_diagnostic_snapshot", {
      description:
        identity === "admin"
          ? "Read a bounded diagnostic snapshot for one specified Crater job as an administrator. This is read-only and does not include raw logs. For a bounded list of jobs, use get_job_diagnostic_snapshots instead."
          : "Read a bounded diagnostic snapshot for one specified job owned by the signed-in user in the active account. This excludes raw logs. For a bounded list of jobs, use get_job_diagnostic_snapshots instead.",
      inputSchema: z.object({ jobName: resourceNameSchema }),
      path: ({ jobName }) =>
        `/api/agent/jobs/${encodeURIComponent(jobName)}/diagnostic`,
    }),
    get_job_diagnostic_snapshots: read("get_job_diagnostic_snapshots", {
      description:
        identity === "admin"
          ? "Read diagnostic snapshots for a previously selected, bounded list of up to 10 authorized Crater jobs as an administrator. Use exactly the job names returned by the bounded list query and never expand the set from total counts."
          : "Read diagnostic snapshots for a previously selected, bounded list of up to 10 jobs owned by the signed-in user in the active account. Use exactly the job names returned by the bounded list query and never expand the set from total counts.",
      inputSchema: z.object({
        jobNames: z.array(resourceNameSchema).min(1).max(10),
      }),
      path: ({ jobNames }) => {
        const query = new URLSearchParams();
        for (const name of new Set(jobNames)) query.append("jobName", name);
        return `/api/agent/job-diagnostics?${query.toString()}`;
      },
    }),
    get_job_detail: read("get_job_detail", {
      description:
        "Read an authorized job's current recorded phase and safe configuration, task replicas, requests and images. Use the exact jobName from list_jobs. Commands, environment variables, raw manifests and credentials are excluded.",
      inputSchema: z.object({ jobName: resourceNameSchema }),
      path: ({ jobName }) =>
        queryPath("jobs/" + encodeURIComponent(jobName) + "/detail", {}),
    }),
    find_job_by_pod: read("find_job_by_pod", {
      description:
        "Resolve an exact Pod name to its authorized Crater job. Returns the job identifier, recorded phase and total resource requests. A retained Pod event means Kubernetes did not find the live Pod and history established the association. The cause of the Pod's absence is unknown from the lookup. Use the returned jobName for history and diagnostics.",
      inputSchema: z.object({ podName: resourceNameSchema }),
      path: ({ podName }) => queryPath("job-by-pod", { podName }),
    }),
    list_job_pods: read("list_job_pods", {
      description:
        "Read Pods owned by an authorized job, with worker task, Pod phase/reason, container states, exit codes, previous termination reasons, restarts and resource requests. Filter by phase or exact Pod name. Historical Pods may no longer be retained.",
      inputSchema: z.object({
        jobName: resourceNameSchema,
        pod: resourceNameSchema.optional(),
        phase: z
          .enum(["Pending", "Running", "Succeeded", "Failed", "Unknown"])
          .optional(),
      }),
      path: ({ jobName, pod, phase }) =>
        queryPath("jobs/" + encodeURIComponent(jobName) + "/pods", {
          pod,
          phase: pod ? undefined : phase,
        }),
    }),
  };
}
