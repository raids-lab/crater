import { z } from "zod";

export const resourceNameSchema = z
  .string()
  .trim()
  .min(1)
  .max(253)
  .regex(
    /^[a-z0-9](?:[-a-z0-9]*[a-z0-9])?(?:\.[a-z0-9](?:[-a-z0-9]*[a-z0-9])?)*$/,
  );

export const pageSchema = {
  page: z.int().min(1).max(1_000).default(1),
  pageSize: z.int().min(1).max(25).default(10),
};

export function queryPath(
  path: string,
  params: Record<string, string | number | boolean | string[] | undefined>,
) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (Array.isArray(value)) {
      for (const entry of value) query.append(key, entry);
    } else if (value !== undefined && value !== "") {
      query.set(key, String(value));
    }
  }
  return query.size
    ? `/api/agent/${path}?${query.toString()}`
    : `/api/agent/${path}`;
}

export const catalogSchema = z.object({
  ...pageSchema,
  search: z.string().trim().max(128).optional(),
});
export const idSchema = z.object({
  id: z.int().min(1).max(4_294_967_295),
});

export const requestResources = z
  .record(z.string().min(1).max(252), z.string().trim().min(1).max(32))
  .refine((values) => {
    const count = Object.keys(values).length;
    return count >= 1 && count <= 16;
  }, "Specify between one and 16 requested resources.");

export function jobResourcesPath(
  path: string,
  resources: Record<string, string>,
  extras: Record<string, string>,
) {
  const query = new URLSearchParams(extras);
  for (const [name, quantity] of Object.entries(resources).sort(
    ([left], [right]) => left.localeCompare(right),
  )) {
    query.append("resource", `${name}=${quantity}`);
  }
  return "/api/agent/" + path + "?" + query.toString();
}
