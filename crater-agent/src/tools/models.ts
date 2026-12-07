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
      "Diagnose Crater model or dataset downloads (including public/Models and public/Datasets paths). Use category and repository search with scope=visible for a named public download. The item source is the stored provider; a name or public path may match more than one provider. Filter by source only when specified. The default user view shows personal created/requested tasks. Use the returned id and scope=visible to recheck the same task and read authorized redacted failure evidence. Progress, last recorded speed, and record update time describe the observed record. For Ready resources, use the catalog to verify availability.",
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
