import { craterCLIUserKnowledge } from "../knowledge/crater-cli.js";
import { platformUserGuideKnowledge } from "../knowledge/platform-user-guide.js";
import { baseInstructions } from "../prompts/base.js";
import { platformGuideInstructions } from "../prompts/platform-guide.js";
import type { AgentIdentity } from "../page-context.js";
import { jobDiagnosisInstructions } from "./job-diagnosis.js";
import { getReadToolMetadata, platformReadTools } from "../tools/registry.js";
import type { AgentSkill } from "./types.js";

export function createPlatformGuideSkill(identity: AgentIdentity): AgentSkill {
  const identityInstructions =
    identity === "admin"
      ? "当前是管理端会话。可读取全平台作业和节点的授权信息；只能推荐 /admin 页面，绝不得推荐 /portal 页面或冒充作业所属用户。"
      : "当前是用户端会话。普通作业列表和诊断只限本人在活动账户下的作业。账户队列摘要可以查看整个活动账户，也可只看本人。只能推荐 /portal 页面。";
  return {
    id: "platform-guide",
    instructions: [
      baseInstructions,
      identityInstructions,
      platformGuideInstructions,
      jobDiagnosisInstructions,
      platformUserGuideKnowledge,
      craterCLIUserKnowledge,
    ].join("\n\n"),
    limitations: [
      "镜像构建只提供说明和列表页面跳转，不支持自动打开或填写构建表单。",
      "作业日志提供限量脱敏片段。调度估算用于准备作业，最终由调度器决定。",
      "作业克隆由 Portal 加载原配置，实际创建仅在用户确认后经原作业表单提交。Agent 模型不能直接写入平台资源。",
      "不能越过当前身份和后端对象权限。",
    ],
    activeTools: [
      "navigate_to_page",
      "navigate_to_job_detail",
      ...platformReadTools.filter(
        (name) =>
          getReadToolMetadata(name)?.identity === undefined ||
          getReadToolMetadata(name)?.identity === identity,
      ),
    ],
  };
}
