export interface AgentSkill {
  readonly id: string;
  readonly instructions: string;
  readonly limitations: readonly string[];
  readonly activeTools: readonly string[];
}

export {
  adminReadTools,
  corePlatformReadTools,
  platformReadTools,
} from "../tools/names.js";
