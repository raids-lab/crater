import type { ToolSet } from "ai";
import { z } from "zod";
import type { AgentIdentity } from "../page-context.js";
import { catalogSchema, queryPath } from "./query.js";
import type { ToolExecutor } from "./executor.js";

export function createAccountsTools(
  executor: ToolExecutor,
  identity: AgentIdentity,
): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    get_current_account: read("get_current_account", {
      description:
        "Read the active Crater account and the current user's role in it. Does not switch accounts.",
      inputSchema: z.object({}),
      path: () => queryPath("current-account", {}),
    }),
    list_my_accounts: read("list_my_accounts", {
      description:
        "List accounts the authenticated user belongs to, with active-account marker, optional name search and pagination.",
      inputSchema: catalogSchema,
      path: (options) => queryPath("my-accounts", options),
    }),
    get_account_resource_usage: read("get_account_resource_usage", {
      description:
        "Read aggregate daily resource use in the active account over complete UTC days. Requires account or platform administrator privileges. Use the returned progress to qualify incomplete data. For your personal current quota use get_resource_quota.",
      inputSchema: z.object({ days: z.int().min(1).max(90).default(7) }),
      path: (options) => queryPath("account-resource-usage", options),
    }),
    ...(identity === "admin" && {
      list_admin_accounts: read("list_admin_accounts", {
        description:
          "List Crater platform accounts as a platform administrator, with optional name search and bounded pagination.",
        inputSchema: catalogSchema,
        path: (options) => queryPath("admin-accounts", options),
      }),
      list_admin_users: read("list_admin_users", {
        description:
          "Find Crater user names, display names and platform roles as a platform administrator. Use a name filter for a focused query. Contact information and credentials are excluded.",
        inputSchema: catalogSchema,
        path: (options) => queryPath("admin-users", options),
      }),
    }),
  };
}
