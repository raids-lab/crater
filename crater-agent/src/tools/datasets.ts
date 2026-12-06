import type { ToolSet } from "ai";
import { catalogSchema, idSchema, queryPath } from "./query.js";
import type { ToolExecutor } from "./executor.js";

export function createDatasetsTools(executor: ToolExecutor): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    list_datasets: read("list_datasets", {
      description:
        "Search the authorized Crater dataset library with pagination and access metadata. No private storage paths are returned.",
      inputSchema: catalogSchema,
      path: (options) => queryPath("datasets", options),
    }),
    get_dataset_detail: read("get_dataset_detail", {
      description:
        "Read authorized Crater dataset metadata by ID, including access, source gating, size and known download or storage state. Use list_datasets to resolve the ID.",
      inputSchema: idSchema,
      path: ({ id }) => queryPath(`datasets/${String(id)}`, {}),
    }),
  };
}
