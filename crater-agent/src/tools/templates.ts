import { catalogSchema, idSchema, queryPath } from "./query.js";
import { readTool } from "./executor.js";

export const templateTools = {
  list_job_templates: readTool({
    description:
      "Find published Crater job templates by name with pagination. Use an ID from the returned list to read configuration and resource requests.",
    inputSchema: catalogSchema,
    path: (options) => queryPath("job-templates", options),
  }),
  get_job_template: readTool({
    description:
      "Read safe configuration for a published template ID, including task images and resource requests when present. Template memory is in GiB. Scripts, form secrets and environment variables are excluded.",
    inputSchema: idSchema,
    path: ({ id }) => queryPath(`job-templates/${String(id)}`, {}),
  }),
};
