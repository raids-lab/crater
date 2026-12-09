import { z } from "zod";
import catalog from "./form-capabilities.json" with { type: "json" };

export const navigationForms = Object.values(catalog.forms).filter(
  (form) => !("inPlaceOnly" in form),
);

export const agentIdentitySchema = z.enum(["user", "admin"]);
export type AgentIdentity = z.infer<typeof agentIdentitySchema>;

const fieldSchema = z.object({
  path: z.string().min(1).max(128),
  label: z.string().min(1).max(512),
  valueType: z.enum([
    "string",
    "number",
    "boolean",
    "string-array",
    "option-array",
    "volume-mount-array",
    "forward-array",
    "env-array",
    "script",
    "tensorboard-source-array",
  ]),
  description: z.string().max(512).optional(),
  usageGuide: z.string().max(512).optional(),
  examples: z.array(z.string().max(128)).max(4).optional(),
  constraints: z
    .object({
      minimum: z.number().optional(),
      maximum: z.number().optional(),
      integer: z.boolean().optional(),
      unit: z.string().max(64).optional(),
      format: z.string().max(512).optional(),
    })
    .refine(
      ({ minimum, maximum }) =>
        minimum === undefined || maximum === undefined || minimum <= maximum,
      "invalid field constraint range",
    )
    .optional(),
  dependencies: z.string().max(512).optional(),
});

const formOptionSchema = z.object({
  value: z.string().min(1).max(512),
  label: z.string().min(1).max(512),
  tags: z.array(z.string().max(64)).max(16).optional(),
});

const formFeedbackSchema = z.object({
  fieldErrors: z
    .array(
      z.object({
        path: z.string().min(1).max(128),
        code: z.string().min(1).max(32),
        reason: z.string().max(160).optional(),
      }),
    )
    .max(16)
    .optional(),
  submission: z
    .object({
      status: z.enum(["pending", "failed", "succeeded"]),
      code: z.string().min(1).max(32).optional(),
      backendCode: z.number().int().nonnegative().max(999999).optional(),
      reason: z.string().max(160).optional(),
    })
    .optional(),
});

export const pageContextSchema = z.object({
  route: z
    .string()
    .max(512)
    .refine(
      (route) => route.startsWith("/portal/") || route.startsWith("/admin/"),
      "unsupported Crater page route",
    ),
  action: z.enum([
    "choose-job-type",
    "choose-template",
    "assist-form",
    "find-platform-resource",
    "recreate-job",
    "diagnose-job",
  ]),
  title: z.string().min(1).max(512),
  prompt: z.string().min(1).max(512),
  form: z
    .object({
      instanceId: z.uuid(),
      capabilityId: z.string().min(1).max(128),
      schemaVersion: z.number().int().positive(),
      title: z.string().min(1).max(512),
      fields: z.array(fieldSchema).min(1).max(64),
      currentValues: z.record(z.string(), z.unknown()),
      defaultValuePaths: z.array(z.string().min(1).max(128)).max(64).optional(),
      feedback: formFeedbackSchema.optional(),
      options: z
        .record(
          z.string(),
          z
            .object({
              items: z.array(formOptionSchema).max(512),
              total: z.number().int().nonnegative(),
              hasMore: z.boolean().optional(),
              status: z.enum(["loading", "error"]).optional(),
            })
            .refine(
              ({ items, total, hasMore, status }) =>
                status
                  ? total === 0 && items.length === 0 && !hasMore
                  : total >= items.length,
              "invalid option count",
            ),
        )
        .optional(),
    })
    .refine(
      ({ defaultValuePaths, currentValues }) =>
        !defaultValuePaths ||
        (new Set(defaultValuePaths).size === defaultValuePaths.length &&
          defaultValuePaths.every((path) =>
            Object.hasOwn(currentValues, path),
          )),
      "default value paths must refer to current fields",
    )
    .refine(
      ({ feedback, fields }) =>
        !feedback?.fieldErrors ||
        (new Set(feedback.fieldErrors.map(({ path }) => path)).size ===
          feedback.fieldErrors.length &&
          feedback.fieldErrors.every(({ path }) =>
            fields.some((field) => field.path === path),
          )),
      "form feedback must refer to registered fields",
    )
    .optional(),
  resource: z
    .object({
      kind: z.literal("job"),
      jobName: z.string().min(1).max(512),
      status: z.string().max(512).optional(),
      jobType: z.string().max(512).optional(),
    })
    .optional(),
});

export type AgentPageContext = z.infer<typeof pageContextSchema>;
