import { z } from "zod";

export const executionPolicySchema = z
  .strictObject({
    maxSteps: z.int().min(2).max(30),
    maxToolCalls: z.int().min(1).max(60),
    maxRepeatedToolCalls: z.int().min(1).max(3),
    maxConcurrentToolCalls: z.int().min(1).max(8),
    totalTimeoutSeconds: z.int().min(60).max(240),
    stepTimeoutSeconds: z.int().min(5).max(120),
    summaryReserveSeconds: z.int().min(10).max(90),
  })
  .refine(
    (p) =>
      p.maxRepeatedToolCalls <= p.maxToolCalls &&
      p.maxConcurrentToolCalls <= p.maxToolCalls &&
      p.stepTimeoutSeconds <= p.totalTimeoutSeconds &&
      p.summaryReserveSeconds <= p.totalTimeoutSeconds - 20,
  );

export type ExecutionPolicy = Readonly<z.infer<typeof executionPolicySchema>>;

// Only used when an older Go backend sends no policy.
export const compatibilityExecutionPolicy: ExecutionPolicy = Object.freeze({
  maxSteps: 10,
  maxToolCalls: 20,
  maxRepeatedToolCalls: 2,
  maxConcurrentToolCalls: 4,
  totalTimeoutSeconds: 240,
  stepTimeoutSeconds: 90,
  summaryReserveSeconds: 40,
});
