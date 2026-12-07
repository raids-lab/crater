import { z } from "zod";
import { catalogSchema, queryPath } from "./query.js";
import { readTool } from "./executor.js";

export const accountTools = {
  get_current_account: readTool({
    feature: "activeAccount",
    description:
      "Read the active Crater account and the current user's role in it. Does not switch accounts.",
    inputSchema: z.object({}),
    path: () => queryPath("current-account", {}),
  }),
  list_my_accounts: readTool({
    description:
      "List accounts the authenticated user belongs to, with active-account marker, optional name search and pagination.",
    inputSchema: catalogSchema,
    path: (options) => queryPath("my-accounts", options),
  }),
  get_account_resource_usage: readTool({
    feature: "accountStatistics",
    description:
      "Read aggregate daily resource use in the active account over complete UTC days. Requires account or platform administrator privileges. Use the returned progress to qualify incomplete data. For your personal current quota use get_resource_quota.",
    inputSchema: z.object({ days: z.int().min(1).max(90).default(7) }),
    path: (options) => queryPath("account-resource-usage", options),
  }),
  list_admin_accounts: readTool({
    identity: "admin",
    description:
      "List Crater platform accounts as a platform administrator, with optional name search and bounded pagination.",
    inputSchema: catalogSchema,
    path: (options) => queryPath("admin-accounts", options),
  }),
  list_admin_users: readTool({
    identity: "admin",
    description:
      "Find Crater user names, display names and platform roles as a platform administrator. Use a name filter for a focused query. Contact information and credentials are excluded.",
    inputSchema: catalogSchema,
    path: (options) => queryPath("admin-users", options),
  }),
};
