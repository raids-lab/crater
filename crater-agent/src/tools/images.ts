import type { ToolSet } from "ai";
import { catalogSchema, idSchema, queryPath } from "./query.js";
import type { ToolExecutor } from "./executor.js";

export function createImagesTools(executor: ToolExecutor): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    list_images: read("list_images", {
      description:
        "Search the authorized Crater image catalog with pagination. Returns registry image references, tags and declared architectures, without credentials. For form patches use the exact value from the current form options.",
      inputSchema: catalogSchema,
      path: (options) => queryPath("images", options),
    }),
    get_image_detail: read("get_image_detail", {
      description:
        "Read one authorized catalog image ID with its registry reference, tags, architecture and visibility. Use list_images to find the ID.",
      inputSchema: idSchema,
      path: ({ id }) => queryPath(`images/${String(id)}`, {}),
    }),
  };
}
