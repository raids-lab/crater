import { z } from "zod";

import type { AgentIdentity } from "../page-context.js";
import { getReadToolMetadata } from "./registry.js";

export const toolAccessSchema = z.object({
  activeAccount: z.boolean(),
  accountStatistics: z.boolean(),
  billing: z.boolean(),
  nodes: z.boolean(),
  monitoring: z.boolean(),
  podLookup: z.boolean().optional(),
  storage: z.boolean(),
  fileMetadata: z.boolean(),
  tensorboard: z.boolean().optional(),
  platformPolicies: z.boolean().optional(),
});

export type ToolAccess = z.infer<typeof toolAccessSchema>;

export function resolveAccessibleTools(
  names: readonly string[],
  identity: AgentIdentity,
  access: ToolAccess | undefined,
  upgradedBackend: boolean,
) {
  return names.filter((name) => {
    const metadata = getReadToolMetadata(name);
    if (!metadata) return true;
    if (metadata.identity && metadata.identity !== identity) return false;
    if (!upgradedBackend && !metadata.legacy) return false;
    if (!access) return true;
    if (
      !access.activeAccount &&
      (metadata.account === "all" ||
        (metadata.account === "user" && identity === "user"))
    )
      return false;
    return !metadata.feature || access[metadata.feature] === true;
  });
}
