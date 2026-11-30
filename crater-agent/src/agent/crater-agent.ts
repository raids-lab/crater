import { createOpenAICompatible } from "@ai-sdk/openai-compatible";
import { ToolLoopAgent } from "ai";

import type { AgentConfig } from "../config.js";
import type { AgentIdentity, AgentPageContext } from "../page-context.js";
import { buildCapabilityContract } from "../prompts/capability-contract.js";
import type { AgentSkill } from "../skills/types.js";
import { selectSkillTools } from "../tools/registry.js";

const effectiveModelAlias = "crater-effective-model";

export function createCraterModel(config: AgentConfig, contextToken: string) {
  const provider = createOpenAICompatible({
    name: "crater",
    baseURL: `${config.backendInternalURL}/api/agent/llm`,
    apiKey: contextToken,
    headers: {
      "X-Crater-Agent-Internal-Token": config.internalToken,
    },
    includeUsage: true,
  });

  return provider(effectiveModelAlias);
}

export function createCraterAgent(
  config: AgentConfig,
  contextToken: string,
  skill: AgentSkill,
  identity: AgentIdentity,
  form?: AgentPageContext["form"],
) {
  return new ToolLoopAgent({
    model: createCraterModel(config, contextToken),
    instructions: [skill.instructions, buildCapabilityContract(skill)].join(
      "\n\n",
    ),
    tools: selectSkillTools(
      skill.activeTools,
      config,
      contextToken,
      identity,
      form,
    ),
    experimental_download: (requestedDownloads) => {
      // The SDK invokes this hook even when a text-only prompt has no assets.
      if (requestedDownloads.length > 0) {
        return Promise.reject(new Error("URL downloads are disabled"));
      }
      return Promise.resolve([]);
    },
  });
}
