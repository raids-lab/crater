import { z } from "zod";
import { queryPath } from "./query.js";
import { readTool } from "./executor.js";

const fileScopeSchema = z.object({
  scope: z.enum(["user", "account"]).default("user"),
  path: z.string().trim().max(512).default("."),
});

export const storageTools = {
  get_storage_quota: readTool({
    feature: "storage",
    description:
      "Read storage directory usage and the enforced quota (bytes) for the signed-in user or permitted active account. Missing quota and unavailable measurements are distinct. Shared filesystem capacity does not establish individual remaining quota.",
    inputSchema: z.object({
      scope: z.enum(["user", "account"]).default("user"),
    }),
    path: (options) => queryPath("storage-quota", options),
  }),
  list_storage_files: readTool({
    feature: "fileMetadata",
    description:
      "List bounded filename metadata in personal storage or the current permitted account directory. Paths are relative to that scope. Search filters names, and nextCursor resumes the traversal. No contents, symlink targets or credential files are returned.",
    inputSchema: fileScopeSchema.extend({
      cursor: z.int().min(0).max(10_000).default(0),
      limit: z.int().min(1).max(25).default(10),
      search: z.string().trim().max(128).optional(),
    }),
    path: (options) => queryPath("storage-file-list", options),
  }),
  get_file_metadata: readTool({
    feature: "fileMetadata",
    description:
      "Read type, size and modification time for a known relative file or directory in personal storage or the current permitted account. Never reads file contents.",
    inputSchema: fileScopeSchema,
    path: (options) => queryPath("storage-file-metadata", options),
  }),
};
