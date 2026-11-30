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
  return context
    ? createFormAssistantSkill(context, identity)
    : createPlatformGuideSkill(identity);
}
