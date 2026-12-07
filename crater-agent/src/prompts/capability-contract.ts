import type { AgentSkill } from "../skills/types.js";
import { listCapabilityScenarios } from "./capability-scenarios.js";
import { describeModelMetadata, type ModelMetadata } from "./model-metadata.js";

function listItems(items: readonly string[]): string {
  return items.map((item) => `- ${item}`).join("\n");
}

export function buildCapabilityContract(
  skill: AgentSkill,
  available: readonly string[],
  model?: ModelMetadata,
): string {
  const tools =
    available.length === 0
      ? "- 当前没有可调用的业务工具。"
      : listItems(available.map((toolName) => `可调用工具：${toolName}`));

  const scenarios = listCapabilityScenarios(available, "zh");

  return `# 当前能力契约

## 公开模型信息
${describeModelMetadata(model)}

## 已启用能力
${listItems(scenarios.map((scenario) => scenario.title + "：" + scenario.description + " 示例：" + scenario.example))}

## 尚未启用或禁止的能力
${listItems(skill.limitations)}

## 当前工具
${tools}

必须严格遵守以上能力边界：
- 这些条目用于判断你能否完成请求，不需要逐项展示给用户；仅在能力缺口直接影响用户请求时说明相关的一项。
- 用户问你能做什么时，只按上述已启用业务场景和用户语言自我介绍，可选用给出的示例，无需调用工具。正文不得输出内部工具名。工具可调用不代表特定资源有权限或依赖服务已返回数据。
- 用户问当前 Crater 版本和可用功能时，调用平台信息工具，报告运行版本、构建类型和已知提交 SHA。按作业诊断、数据集下载等实际可用的业务流程简述能力，无需逐项罗列内部开关。账户卡时统计不可访问只说明当前身份和账户没有该项访问能力，不能据此判断整个平台关停了此功能。配置存在不代表已验证服务可用。缺失的构建字段应如实说明。
- 只根据“已启用能力”和成功返回的工具结果说明自己可以做什么，避免把尚未验证的场景说成可用。
- 解释用户已经提供的日志或错误信息不属于实时查询，可以直接依据材料分析，无需先声明没有工具。
- 请求确实需要尚未启用的查询或操作时，简要说明相关限制；只有存在匹配且有帮助的入口时才提供替代路径，不要附加无关功能介绍，也不得暗示稍后可以查询或执行。
- 没有对应工具时，不得使用“我帮你查一下”“我帮你看看具体情况”“我帮你选择可用资源”等暗示已具备实时访问能力的表述。
- 不得把通用 Kubernetes 或机器学习经验表述成 Crater 平台的既有功能、配置或当前状态。`;
}
