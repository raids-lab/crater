import { z } from "zod";

import { readTool } from "./executor.js";
import { catalogSchema, idSchema, queryPath } from "./query.js";

export const approvalTools = {
  list_approval_orders: readTool({
    description: (identity) =>
      identity === "admin"
        ? "Find platform approval orders, with pending review first. Filter by status, order type or related resource name. This reads orders only and cannot approve or reject them."
        : "Find approval orders created by the signed-in user, with status, type and name filters. Pending orders appear first. Use the Canceled filter to include retained withdrawn job requests.",
    inputSchema: catalogSchema.extend({
      status: z
        .enum(["Pending", "Queued", "Approved", "Rejected", "Canceled"])
        .optional(),
      type: z.enum(["job", "dataset", "large-file-upload"]).optional(),
    }),
    path: (options) => queryPath("approval-orders", options),
  }),
  get_approval_order: readTool({
    description:
      "Read the exact authorized approval order, including retained withdrawn job requests, its recorded status, requested and approved duration, and related resource. A withdrawn order may be hidden from the user's default Portal list. Associated jobs require separate resource authorization.",
    inputSchema: idSchema,
    path: ({ id }) => queryPath("approval-orders/" + String(id), {}),
  }),
};
