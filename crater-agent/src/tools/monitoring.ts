import { z } from "zod";
import { resourceNameSchema, queryPath } from "./query.js";
import { readTool } from "./executor.js";

export const monitoringTools = {
  get_gpu_utilization: readTool({
    feature: "monitoring",
    timeoutMs: 30_000,
    description:
      "Read at most one DCGM reading per node and GPU index, with the latest valid sample and timestamp for each metric in the requested window. Workload is a separately timestamped authorized association from the latest sample; it may differ from the workload measured by older samples. Missing samples or associations do not establish current idleness or capacity.",
    inputSchema: z.object({
      nodes: z.array(resourceNameSchema).min(1).max(8),
      device: z
        .string()
        .regex(/^\d{1,16}$/)
        .optional(),
      windowSeconds: z.int().min(60).max(900).default(300),
    }),
    path: ({ nodes, device, windowSeconds }) =>
      queryPath("gpu-utilization", {
        windowSeconds,
        device,
        node: [...new Set(nodes)].sort(),
      }),
  }),
  get_job_resource_metrics: readTool({
    account: "user",
    timeoutMs: 45_000,
    description:
      "Read metrics for an authorized job or Pod. Without metrics, return the stored profile for history when available or an aggregate over the recent window (default 15 minutes, maximum four hours). Set fromStart=true with windowSeconds for a window beginning at execution start. To draw a chart or read Pod network throughput, request up to four named metrics. Return the observed window, numeric samples, summaries and gaps. Null samples are gaps. networkShared means Pod network counters cannot be attributed because a selected Pod uses host networking. Never attribute node-only RDMA counters to a job.",
    inputSchema: z.object({
      jobName: resourceNameSchema,
      pod: resourceNameSchema.optional(),
      windowSeconds: z.int().min(60).max(14_400).optional(),
      fromStart: z.boolean().optional(),
      metrics: z
        .array(
          z.enum([
            "cpu",
            "memory",
            "gpu_util",
            "gpu_memory",
            "gpu_sm_active",
            "gpu_sm_occupancy",
            "gpu_tensor_active",
            "gpu_dram_active",
            "network_rx",
            "network_tx",
          ]),
        )
        .min(1)
        .max(4)
        .optional(),
    }),
    path: ({ jobName, pod, windowSeconds, fromStart, metrics }) =>
      queryPath(`jobs/${encodeURIComponent(jobName)}/resource-metrics`, {
        pod,
        windowSeconds,
        fromStart: fromStart === true ? true : undefined,
        metric: metrics ? [...new Set(metrics)].sort() : undefined,
      }),
  }),
  get_node_network_metrics: readTool({
    feature: "monitoring",
    timeoutMs: 40_000,
    description:
      "Read a Kubernetes node's Prometheus time series for network interface and InfiniBand/RDMA receive and transmit throughput. Rates sum the available interface or RDMA port counters. Node interfaces can include virtual interfaces. Results describe the node and cannot establish any job's RDMA usage. Missing samples are unknown.",
    inputSchema: z.object({
      nodeName: resourceNameSchema,
      windowSeconds: z.int().min(60).max(14_400).default(900),
    }),
    path: ({ nodeName, windowSeconds }) =>
      queryPath(`nodes/${encodeURIComponent(nodeName)}/network-metrics`, {
        windowSeconds,
      }),
  }),
  get_job_logs: readTool({
    account: "user",
    description:
      "Read bounded redacted diagnostic excerpts for one authorized job Pod and container, including recognized Python dependency names, file names and traceback locations. Use previous=true for the last terminated container instance after a restart. Select relative sinceSeconds or RFC3339 since and optional until. Keyword matches only visible diagnostic text or categories. Correlate with events and exit status; arbitrary log messages are excluded.",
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
