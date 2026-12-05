import type { ToolSet } from "ai";
import { catalogSchema, idSchema, queryPath } from "./query.js";
import type { ToolExecutor } from "./executor.js";

export function createTemplatesTools(executor: ToolExecutor): ToolSet {
  const read = executor.tool.bind(executor);
  return {
    list_job_templates: read("list_job_templates", {
      description:
        "Find published Crater job templates by name with pagination. Use an ID from the returned list to read configuration and resource requests.",
      inputSchema: catalogSchema,
      path: (options) => queryPath("job-templates", options),
    }),
    get_job_template: read("get_job_template", {
      description:
        "Read safe configuration for a published template ID, including task images and resource requests when present. Template memory is in GiB. Scripts, form secrets and environment variables are excluded.",
      inputSchema: idSchema,
      path: ({ id }) => queryPath(`job-templates/${String(id)}`, {}),
    }),
  };
}
