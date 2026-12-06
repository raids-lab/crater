import type { ToolSet } from "ai";
import { z } from "zod";
import { queryPath, resourceNameSchema } from "./query.js";
import type { ToolExecutor } from "./executor.js";

export function createPlatformTools(executor: ToolExecutor): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    get_platform_info: read("get_platform_info", {
      description:
        "Read the running Crater version and known configured feature flags. For feature workflows, use the built-in platform guide and distinguish unknown deployment capabilities.",
      inputSchema: z.object({}),
      path: () => queryPath("platform-info", {}),
    }),
    get_platform_policies: read("get_platform_policies", {
      description:
        "Read current cleanup rules and their scheduler registration, TensorBoard timeouts, download limits, and whether billing admission is active. For an exact job, use topic=cleanup and jobName to read its lock, age, threshold checks and any matching cleaner execution records. Unknown scheduling and a missing cleanup record do not establish a cause. Use existing queue, quota and monitoring tools for current usage.",
      inputSchema: z.object({
        topic: z
          .enum(["all", "cleanup", "tensorboard", "limits"])
          .default("all"),
        jobName: resourceNameSchema.optional(),
      }),
      path: (input) => queryPath("platform-policies", input),
    }),
  };
}
