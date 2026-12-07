import { z } from "zod";
import { catalogSchema, idSchema, queryPath } from "./query.js";
import { readTool } from "./executor.js";

export const modelTools = {
  list_models: readTool({
    account: "user",
    description:
      "Search the authorized Crater model library by name with pagination. Registered items are catalog records; they do not establish runtime availability or permission to access an upstream gated source.",
    inputSchema: catalogSchema,
    path: (options) => queryPath("models", options),
  }),
  get_model_detail: readTool({
    account: "user",
    description:
      "Read authorized Crater model catalog metadata by ID, including size, source, model type and download state when known. Architecture may be unknown. Use list_models to resolve the ID.",
    inputSchema: idSchema,
    path: ({ id }) => queryPath(`models/${String(id)}`, {}),
  }),
  list_download_tasks: readTool({
    description:
      "Diagnose Crater model or dataset downloads, including public/Models and public/Datasets paths. Search the repository name with scope=visible for public tasks. A name or path may match more than one source; use each task's stored provider. The default user view shows personal created/requested tasks. Recheck the exact task with id and scope=visible for authorized redacted failure evidence and public storage metadata for Ready records, even when the catalog has no entry. Progress, last recorded speed and update time describe the observed record.",
    inputSchema: catalogSchema.extend({
      id: idSchema.shape.id.optional(),
      source: z.enum(["huggingface", "modelscope"]).optional(),
      scope: z.enum(["mine", "visible"]).optional(),
      category: z.enum(["model", "dataset"]).optional(),
      status: z
        .enum(["Pending", "Downloading", "Paused", "Ready", "Failed"])
        .optional(),
    }),
    path: (options) => queryPath("download-tasks", options),
  }),
};
