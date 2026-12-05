import { tool, type ToolSet } from "ai";
import { z } from "zod";

import type { AgentIdentity, AgentPageContext } from "../page-context.js";
import { formPatchesSchema } from "../form-patches.js";

const userNavigationPaths = [
  "/portal/overview",
  "/portal/monitor/gpu",
  "/portal/monitor/idle",
  "/portal/monitor/network",
  "/portal/jobs/new/jupyter-job",
  "/portal/jobs/new/webide-job",
  "/portal/jobs/new/single-job",
  "/portal/jobs/new/pytorch-ddp-job",
  "/portal/jobs/new/tensorflow-ps-job",
  "/portal/jobs/inter",
  "/portal/jobs/custom",
  "/portal/templates",
  "/portal/env/images",
  "/portal/env/registry",
  "/portal/data/datasets",
  "/portal/data/models",
  "/portal/data/blocks",
  "/portal/files",
  "/portal/more/orders",
  "/portal/more/user",
] as const;

const adminNavigationPaths = [
  "/admin/jobs",
  "/admin/more/orders",
  "/admin/cluster/nodes",
  "/admin/cluster/resources",
  "/admin/monitor/gpu",
  "/admin/monitor/idle",
  "/admin/monitor/network",
  "/admin/env/registry",
  "/admin/data",
  "/admin/agent",
  "/admin/more",
] as const;

function createNavigationTool(identity: AgentIdentity) {
  const paths =
    identity === "admin" ? adminNavigationPaths : userNavigationPaths;
  return tool({
    description:
      identity === "admin"
        ? "After completing requested read queries and the user-facing answer, propose allowlisted Crater administrator destinations as final confirmation cards. For multiple requested pages, call this tool once per destination in the requested order; do not skip intermediate pages or claim only one card is supported. Each card needs user confirmation. Never use a /portal path."
        : "After completing requested read queries and the user-facing answer, propose allowlisted Crater user destinations as final confirmation cards. For multiple requested pages, call this tool once per destination in the requested order; do not skip intermediate pages or claim only one card is supported. Each card needs user confirmation. Never use an /admin path.",
    inputSchema: z
      .object({
        path: z.enum(paths),
        label: z.string().min(1).max(80),
        reason: z.string().min(1).max(300),
        approvalOrderId: z
          .int()
          .positive()
          .max(4_294_967_295)
          .optional()
          .describe(
            "For the allowlisted approval-order list path only, open a specific readable order ID after confirmation.",
          ),
        editApprovalOrder: z
          .boolean()
          .optional()
          .describe(
            "Open the editor for a known Pending order owned by the current user. No changes are submitted by navigation.",
          ),
        assistForm: z
          .boolean()
          .default(false)
          .describe(
            "True only when the user requests assistance with a supported form after navigation. False for navigation only, explanations, image-build pages, or an explicit request not to fill the form. Image builds are manual only.",
          ),
        capabilityId: z
          .enum([
            "approval.job-request",
            "job.jupyter",
            "job.webide",
            "job.single",
            "job.pytorch-ddp",
            "job.tensorflow-ps",
            "image.import",
            "data.dataset-create",
            "data.model-create",
            "data.shared-file-create",
            "data.model-download",
            "data.dataset-download",
          ])
          .optional()
          .describe(
            "For supported form assistance, identify the exact target form. Image-build forms are not supported. Do not confuse a listing page with its form.",
          ),
      })
      .refine((input) => {
        if (input.approvalOrderId !== undefined) {
          return (
            !input.assistForm &&
            input.path.endsWith("/more/orders") &&
            (!input.editApprovalOrder || identity === "user")
          );
        }
        if (input.editApprovalOrder) return false;
        return (
          input.capabilityId !== "approval.job-request" ||
          (identity === "user" &&
            input.path === "/portal/more/orders" &&
            input.assistForm)
        );
      }, "Approval actions must target the allowlisted approval page and current identity"),
  });
}

const navigateToJobDetailTool = tool({
  description:
    "After completing the user-facing answer, propose opening the detail page for one exact Crater job among the final confirmation cards. For multiple requested destinations, keep the requested order. Use the jobName returned by an authorized job query. The browser selects the administrator or user route from the current identity; never use navigate_to_page for a job detail.",
  inputSchema: z.object({
    jobName: z
      .string()
      .trim()
      .min(1)
      .max(253)
      .regex(/^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/),
    label: z.string().min(1).max(80),
    reason: z.string().min(1).max(300),
  }),
});

function createFormPatchTool(form?: AgentPageContext["form"]) {
  return tool({
    description:
      "After completing the user-facing answer, propose an allowlisted patch for the currently registered Crater form as the final response item. Never call this before the answer. The browser applies it only after user confirmation.",
    inputSchema: z
      .object({
        instanceId: z
          .uuid()
          .describe(
            "Copy the current form instanceId exactly. It prevents applying a proposal to a reopened form.",
          ),
        capabilityId: z.string().min(1).max(128),
        schemaVersion: z.number().int().positive(),
        summary: z.string().min(1).max(300),
        patches: formPatchesSchema(form).refine(
          (patches) => patches.length > 0,
          "Explain without a card when no fields can be filled",
        ),
      })
      .refine(
        (proposal) =>
          form &&
          proposal.instanceId === form.instanceId &&
          proposal.capabilityId === form.capabilityId &&
          proposal.schemaVersion === form.schemaVersion,
        "Active form changed",
      ),
  });
}

export function createActionTools(
  identity: AgentIdentity,
  form?: AgentPageContext["form"],
): ToolSet {
  return {
    navigate_to_page: createNavigationTool(identity),
    navigate_to_job_detail: navigateToJobDetailTool,
    propose_form_patch: createFormPatchTool(form),
  } as unknown as ToolSet;
}
