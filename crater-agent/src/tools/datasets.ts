import { z } from "zod";
import { catalogSchema, idSchema, queryPath } from "./query.js";
import { readTool } from "./executor.js";

export const datasetTools = {
  list_datasets: readTool({
    account: "user",
    description:
      "Search the authorized Crater dataset catalog by repository name (owner/name) or public/Datasets/owner/name. A catalog match is a registered dataset, independent of the user’s download request history.",
    inputSchema: catalogSchema,
    path: (options) => queryPath("datasets", options),
  }),
  get_dataset_detail: readTool({
    account: "user",
    description:
      "Read authorized Crater dataset metadata by catalog ID, including access, upstream gating, size, any linked download task and known storage state. Set checkStorage=true to verify the public entry through the authorized catalog record, for example when a Ready download is still inaccessible.",
    inputSchema: idSchema.extend({ checkStorage: z.boolean().optional() }),
    path: ({ id, checkStorage }) =>
      queryPath(`datasets/${String(id)}`, { checkStorage }),
  }),
};
