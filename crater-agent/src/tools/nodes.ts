import type { ToolSet } from "ai";
import { z } from "zod";
import { resourceNameSchema, queryPath } from "./query.js";
import type { ToolExecutor } from "./executor.js";

export function createNodesTools(executor: ToolExecutor): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    list_nodes: read("list_nodes", {
      description:
        "List Crater cluster nodes with Kubernetes-reported capacity and allocatable resources, Pod request totals, and allocatable-minus-requested estimates. These are not live usage, free disk bytes, GPU health, or a scheduling guarantee.",
      inputSchema: z.object({}),
      path: () => "/api/agent/nodes",
    }),
    get_node_capacity: read("get_node_capacity", {
      description:
        "Read one node's Kubernetes Capacity, Allocatable, active Pod resource Requests, and max(Allocatable - Requests, 0) estimate. GPU counts are scheduling resource quantities, not proof of healthy/free cards; ephemeral-storage Allocatable is not current free disk space. Do not claim that an estimated GPU count is usable or that ephemeral-storage Allocatable is free disk.",
      inputSchema: z.object({ nodeName: resourceNameSchema }),
      path: ({ nodeName }) =>
        `/api/agent/nodes/${encodeURIComponent(nodeName)}/capacity`,
    }),
    get_cluster_capacity: read("get_cluster_capacity", {
      description:
        "Read a point-in-time Kubernetes resource summary. Accelerator Capacity totals cover all nodes; Allocatable, Pod Requests and max(Allocatable - Requests, 0) cover only Ready, schedulable nodes. GPU estimates do not prove device health or free cards; ephemeral-storage figures are not current free disk bytes or a scheduling guarantee.",
      inputSchema: z.object({}),
      path: () => "/api/agent/capacity",
    }),
    get_node_health: read("get_node_health", {
      description:
        "Read Kubernetes readiness, schedulability and condition states for a named node. Warning information is restricted to platform administrators. Unknown accelerator health cannot be inferred from node capacity.",
      inputSchema: z.object({ nodeName: resourceNameSchema }),
      path: ({ nodeName }) =>
        queryPath(`nodes/${encodeURIComponent(nodeName)}/health`, {}),
    }),
  };
}
