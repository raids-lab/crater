import type { ToolSet } from "ai";
import { z } from "zod";
import { catalogSchema, idSchema, queryPath } from "./query.js";
import type { ToolExecutor } from "./executor.js";

export function createModelsTools(executor: ToolExecutor): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    list_models: read("list_models", {
      description:
        "Search the authorized Crater model library by name with pagination. Registered items are catalog records; they do not establish runtime availability or permission to access an upstream gated source.",
      inputSchema: catalogSchema,
      path: (options) => queryPath("models", options),
    }),
    get_model_detail: read("get_model_detail", {
      description:
        "Read authorized Crater model catalog metadata by ID, including size, source, model type and download state when known. Architecture may be unknown. Use list_models to resolve the ID.",
      inputSchema: idSchema,
      path: ({ id }) => queryPath(`models/${String(id)}`, {}),
    }),
    list_download_tasks: read("list_download_tasks", {
      description:
        "Read model or dataset download tasks and observed progress. For users, only tasks the current user created or requested are in scope. Unknown sizes or missing tasks do not prove completion or failure.",
      inputSchema: catalogSchema.extend({
        category: z.enum(["model", "dataset"]).optional(),
        status: z
          .enum(["Pending", "Downloading", "Paused", "Ready", "Failed"])
          .optional(),
      }),
      path: (options) => queryPath("download-tasks", options),
    }),
  };
}
