import { z } from "zod";
import type { AgentPageContext } from "./page-context.js";

type Form = NonNullable<AgentPageContext["form"]>;
const fieldValues = {
  string: z.string(),
  number: z.number(),
  boolean: z.boolean(),
  "string-array": z.array(z.string()),
  "option-array": z.array(z.object({ value: z.string() })),
  "volume-mount-array": z.array(
    z.object({
      type: z.union([z.literal(1), z.literal(2)]),
      subPath: z.string(),
      mountPath: z.string(),
      datasetID: z.number().int().nonnegative().optional(),
    }),
  ),
  "forward-array": z.array(
    z.object({ name: z.string(), port: z.number().int().min(1).max(65_535) }),
  ),
};

export function formPatchesSchema(form?: Form) {
  return z
    .array(
      z.object({
        path: z.string().min(1).max(128),
        value: z.unknown(),
        reason: z.string().trim().min(1).max(300),
      }),
    )
    .max(32)
    .superRefine((patches, context) => {
      if (!form) {
        context.addIssue({ code: "custom", message: "No active form" });
        return;
      }
      const fields = new Map(form.fields.map((field) => [field.path, field]));
      const seen = new Set<string>();
      for (const [index, patch] of patches.entries()) {
        const field = fields.get(patch.path);
        const validOption =
          (!patch.path.endsWith(".resource.gpu.model") &&
            !patch.path.endsWith(".image.imageLink")) ||
          form.options?.[patch.path]?.items.some(
            (item) => item.value === patch.value,
          );
        if (
          !field ||
          seen.has(patch.path) ||
          !fieldValues[field.valueType].safeParse(patch.value).success ||
          !validOption
        ) {
          context.addIssue({
            code: "custom",
            path: [index],
            message: "Patch does not match the active form field or options",
          });
        }
        seen.add(patch.path);
      }
    });
}
