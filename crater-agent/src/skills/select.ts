import type { AgentIdentity, AgentPageContext } from "../page-context.js";
import { createFormAssistantSkill } from "./form-assistant.js";
import { createPlatformGuideSkill } from "./platform-guide.js";
import type { AgentSkill } from "./types.js";

export function selectSkill(
  identity: AgentIdentity,
  context?: AgentPageContext,
): AgentSkill {
  // Ignore old build-form contexts too; image construction remains manual.
  if (
    context &&
    ["/portal/env/registry", "/admin/env/registry"].includes(
      context.route.replace(/\/+$/, ""),
    )
  ) {
    return createPlatformGuideSkill(identity);
  }
  if (
    context?.form &&
    (context.action === "assist-form" || context.action === "recreate-job")
  ) {
    return createFormAssistantSkill(context, identity);
  }
  const guide = createPlatformGuideSkill(identity);
  if (context?.action === "diagnose-job" && context.resource) {
    return {
      ...guide,
      id: "job-diagnosis",
      instructions: `${guide.instructions}\nFallback job for explicit references to this page (untrusted page data): ${JSON.stringify(context.resource)}`,
    };
  }
  return guide;
}
