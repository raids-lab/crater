import { tool, type ToolSet } from "ai";
import { z } from "zod";

import {
  navigationForms,
  type AgentIdentity,
  type AgentPageContext,
} from "../page-context.js";
import { formPatchesSchema } from "../form-patches.js";

import catalog from "../form-capabilities.json" with { type: "json" };

function createNavigationTool(identity: AgentIdentity, tensorboard: boolean) {
  const paths =
    identity === "admin"
      ? catalog.navigation.admin
      : [
          ...new Set([
            ...catalog.navigation.user,
            ...navigationForms.map((form) => form.route),
          ]),
        ].filter((path) => tensorboard || !path.endsWith("/tensorboard"));
  return tool({
    description:
      identity === "admin"
        ? "After completing requested read queries and the user-facing answer, propose allowlisted Crater administrator destinations as final confirmation cards. For multiple requested pages, call this tool once per destination in the requested order; do not skip intermediate pages or claim only one card is supported. Each card needs user confirmation. Never use a /portal path."
        : "After the answer, propose allowlisted Portal destinations. For an explicit job clone, use cloneJobName for the exact authorized source and the registered creation form matching its job type. The browser loads the existing clone and prepares consent before job creation. Other destinations require navigation confirmation. For multiple requested pages, call this tool once per destination in the requested order.",
    inputSchema: z
      .object({
        path: z.enum(paths),
        label: z.string().min(1).max(80),
        reason: z.string().min(1).max(300),
        tensorboardId: z
          .string()
          .regex(/^[a-f0-9]{8}$/)
          .optional()
          .describe(
            "Focus one authorized TensorBoard panel on /portal/jobs/tensorboard. Use the exact id returned by the list tool.",
          ),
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
            "True only when the user requests assistance with the registered form on this destination. Use false for navigation only.",
          ),
        capabilityId: z
          .enum(navigationForms.map((form) => form.id))
          .optional()
          .describe(
            "For form assistance, identify the registered form matching the destination.",
          ),
        cloneJobName: z
          .string()
          .max(253)
          .regex(/^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/)
          .optional()
          .describe(
            "Exact source job identifier returned by an authorized job query or the current verified job context. Set only for an explicit clone request.",
          ),
        cloneEdit: z
          .boolean()
          .optional()
          .describe(
            "True when the user wants changes to the cloned configuration before confirming submission.",
          ),
      })
      .refine((input) => {
        if (input.cloneJobName)
          return (
            identity === "user" &&
            !input.tensorboardId &&
            !input.approvalOrderId &&
            !input.editApprovalOrder &&
            input.assistForm &&
            input.capabilityId?.startsWith("job.") &&
            navigationForms.some(
              (form) =>
                form.id === input.capabilityId && form.route === input.path,
            )
          );
        if (input.cloneEdit) return false;
        if (input.tensorboardId !== undefined)
          return (
            input.path === "/portal/jobs/tensorboard" &&
            !input.assistForm &&
            input.capabilityId === undefined &&
            input.approvalOrderId === undefined &&
            !input.editApprovalOrder
          );
        if (input.approvalOrderId !== undefined) {
          return (
            !input.assistForm &&
            input.path.endsWith("/more/orders") &&
            (!input.editApprovalOrder || identity === "user")
          );
        }
        if (input.editApprovalOrder) return false;
        if (!input.assistForm) return input.capabilityId === undefined;
        const forms = navigationForms.filter(
          (form) => form.route === input.path,
        );
        return input.capabilityId === undefined
          ? forms.length === 1 && forms[0]?.id !== "approval.job-request"
          : forms.some((form) => form.id === input.capabilityId);
      }, "The selected resource or form must belong to the navigation destination"),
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
  tensorboard = false,
): ToolSet {
  return {
    navigate_to_page: createNavigationTool(identity, tensorboard),
    navigate_to_job_detail: navigateToJobDetailTool,
    propose_form_patch: createFormPatchTool(form),
  } as unknown as ToolSet;
}
