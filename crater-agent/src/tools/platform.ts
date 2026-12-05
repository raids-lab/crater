import type { ToolSet } from "ai";
import { z } from "zod";
import { queryPath } from "./query.js";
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
  };
}
