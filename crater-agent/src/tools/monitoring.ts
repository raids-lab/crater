import type { ToolSet } from "ai";
import { z } from "zod";
import { resourceNameSchema, queryPath } from "./query.js";
import type { ToolExecutor } from "./executor.js";

export function createMonitoringTools(executor: ToolExecutor): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    get_gpu_utilization: read("get_gpu_utilization", {
      description:
        "Read the latest real DCGM compute utilization and used GPU memory samples for up to eight named nodes. Sample times can differ. Missing values are unknown, not zero. Associated job names are returned only when authorized. Narrow to a GPU index when useful.",
      inputSchema: z.object({
        nodes: z.array(resourceNameSchema).min(1).max(8),
        device: z
          .string()
          .regex(/^\d{1,16}$/)
          .optional(),
        windowSeconds: z.int().min(60).max(900).default(300),
      }),
      path: ({ nodes, device, windowSeconds }) => {
        const params = new URLSearchParams({
          windowSeconds: String(windowSeconds),
        });
        if (device !== undefined) params.set("device", device);
        for (const node of [...new Set(nodes)].sort())
          params.append("node", node);
        return `/api/agent/gpu-utilization?${params.toString()}`;
      },
    }),
    get_job_resource_metrics: read("get_job_resource_metrics", {
      description:
        "Read an authorized job's resource requests and observed CPU cores, memory MiB, GPU utilization ratio (0–1), and GPU memory MiB. A stored profile describes a historical window; live-window results are aggregates across observed samples. Absent metrics are unknown.",
      inputSchema: z.object({
        jobName: resourceNameSchema,
        pod: resourceNameSchema.optional(),
        windowSeconds: z.int().min(60).max(14_400).optional(),
      }),
      path: ({ jobName, pod, windowSeconds }) =>
        queryPath(`jobs/${encodeURIComponent(jobName)}/resource-metrics`, {
          pod,
          windowSeconds,
        }),
    }),
    get_job_logs: read("get_job_logs", {
      description:
        "Read bounded diagnostic categories for one authorized job Pod and container. Use previous=true for the last terminated container instance after a restart. Select either relative sinceSeconds or RFC3339 since and optional until. Keyword is a case-insensitive literal within the retrieved window. Returns counts and coverage without raw lines; correlate categories with events and exit status.",
      inputSchema: z.object({
        jobName: resourceNameSchema,
        pod: resourceNameSchema.optional(),
        container: resourceNameSchema.max(63).optional(),
        tailLines: z.int().min(1).max(200).default(50),
        sinceSeconds: z.int().min(1).max(86_400).optional(),
        previous: z.boolean().default(false),
        keyword: z.string().trim().min(1).max(96).optional(),
        since: z.iso.datetime({ offset: true }).optional(),
        until: z.iso.datetime({ offset: true }).optional(),
      }),
      path: ({ jobName, ...range }) =>
        queryPath(`jobs/${encodeURIComponent(jobName)}/logs`, {
          ...range,
          since: range.since ? new Date(range.since).toISOString() : undefined,
          until: range.until ? new Date(range.until).toISOString() : undefined,
        }),
    }),
  };
}
