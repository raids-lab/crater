import { z } from "zod";
import { queryPath, resourceNameSchema } from "./query.js";
import { readTool } from "./executor.js";

export const platformTools = {
  get_platform_info: readTool({
    description:
      "Read the running Crater backend version, build type, commit SHA, build time, and known feature availability for the current identity. Describe user-facing workflows using the current capability contract and verified feature status.",
    inputSchema: z.object({}),
    path: () => queryPath("platform-info", {}),
  }),
  get_platform_policies: readTool({
    feature: "platformPolicies",
    timeoutMs: 35_000,
    description:
      "Read current cleanup rules and their scheduler registration, TensorBoard timeouts, and billing admission. Use topic=limits for the signed-in user's download limits and usage across model and dataset submissions. The counts do not identify the task using a slot; reusing a public download does not reserve a slot. For an exact job, use topic=cleanup and jobName to read its lock, age, threshold checks and any matching cleaner execution records. Unknown scheduling and a missing cleanup record do not establish a cause. Use existing queue, quota and monitoring tools for current usage.",
    inputSchema: z.object({
      topic: z.enum(["all", "cleanup", "tensorboard", "limits"]).default("all"),
      jobName: resourceNameSchema.optional(),
    }),
    path: (input) => queryPath("platform-policies", input),
  }),
};
