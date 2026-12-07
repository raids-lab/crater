import { catalogSchema, idSchema, queryPath } from "./query.js";
import { readTool } from "./executor.js";

export const imageTools = {
  list_images: readTool({
    account: "user",
    description:
      "Search the authorized Crater image catalog with pagination. Returns registry image references, tags and declared architectures, without credentials. For form patches use the exact value from the current form options.",
    inputSchema: catalogSchema,
    path: (options) => queryPath("images", options),
  }),
  get_image_detail: readTool({
    account: "user",
    description:
      "Read one authorized catalog image ID with its registry reference, tags, architecture and visibility. Use list_images to find the ID.",
    inputSchema: idSchema,
    path: ({ id }) => queryPath(`images/${String(id)}`, {}),
  }),
};
