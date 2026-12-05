import { z } from "zod";

export const modelMetadataSchema = z.object({
  name: z
    .string()
    .max(128)
    .regex(/^[a-zA-Z0-9][a-zA-Z0-9._:/-]*$/)
    .optional(),
  source: z.enum(["personal", "platform", "backup"]),
  degraded: z.boolean(),
  reason: z.literal("personal_config_incomplete").optional(),
  modalities: z.array(z.literal("text")).max(1),
  toolSupport: z.enum(["unverified", "available"]),
});

export type ModelMetadata = z.infer<typeof modelMetadataSchema>;

export function describeModelMetadata(
  model: ModelMetadata | undefined,
): string {
  if (!model) {
    return "后端未提供当前模型元信息。用户询问时说明当前型号或来源无法核实，不要根据训练记忆、历史对话或请求内容猜测。";
  }
  const source =
    model.source === "personal"
      ? "当前使用用户个人 API 配置"
      : model.source === "platform"
        ? "当前使用平台默认模型配置"
        : "当前使用平台备用模型配置";
  const details = [
    source,
    model.name
      ? "本轮实际请求的公开模型名称：" + model.name
      : "当前实际调用的模型名称未公开",
    model.degraded ? "当前处于备用或降级状态" : "当前未处于备用或降级状态",
    model.reason === "personal_config_incomplete"
      ? "个人模型配置不完整，使用了平台配置"
      : "",
    model.modalities.includes("text") ? "当前接口接收文本" : "",
    model.toolSupport === "available"
      ? "底层模型工具调用已确认可用"
      : "底层模型工具调用支持尚未预先验证",
  ];
  return (
    details.filter(Boolean).join("。") +
    "。这些公开状态可以直接回答给用户。工具能力以本轮实际启用的场景与运行结果为准。"
  );
}
