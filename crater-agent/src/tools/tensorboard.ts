import type { ToolSet } from "ai";
import { z } from "zod";

import type { ToolExecutor } from "./executor.js";
import { catalogSchema, queryPath, resourceNameSchema } from "./query.js";

export function createTensorboardTools(executor: ToolExecutor): ToolSet {
  return {
    list_tensorboards: executor.tool("list_tensorboards", {
      description:
        "List owned TensorBoard panels, optionally by display name or exact ID, with scheduler and readiness status, known failure category and expiration. Use the exact id to propose focusing a panel on its authenticated platform page.",
      inputSchema: catalogSchema.extend({
        id: z
          .string()
          .regex(/^[a-f0-9]{8}$/)
          .optional(),
      }),
      path: (input) => queryPath("tensorboards", input),
    }),
    get_tensorboard_source_config: executor.tool(
      "get_tensorboard_source_config",
      {
        description:
          "Read the log directory declared by one owned source job in the active account. Use the exact jobName from a Crater job query. An undeclared directory or a declared directory without event files may still be configured in the existing creation form. This does not check whether the job has written events.",
        inputSchema: z.object({ jobName: resourceNameSchema }),
        path: ({ jobName }) =>
          queryPath(`tensorboard-sources/${encodeURIComponent(jobName)}`, {}),
      },
    ),
  };
}
