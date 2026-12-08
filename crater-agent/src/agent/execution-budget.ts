import type { ExecutionPolicy } from "./execution-policy.js";

export type SummaryReason =
  | "step_limit"
  | "call_limit"
  | "query_deadline"
  | "no_progress"
  | "model_step_timeout";

export class ExecutionBudget {
  private readonly endAt: number;
  private readonly queryEndAt: number;
  private lastStepUsableResults = 0;
  private stagnantSteps = 0;
  private executions = 0;
  private successes = 0;
  private usableResults = 0;
  private logicalCalls = 0;
  private cached = 0;
  private skipped = 0;
  private modelSteps = 0;
  private completedSteps = 0;
  private sdkToolCalls = 0;
  private stepDeadline = Infinity;
  private summarizing = false;
  readonly signal: AbortSignal;
  modelSignal: AbortSignal;
  summaryReason: SummaryReason | undefined;

  constructor(
    readonly policy: ExecutionPolicy,
    readonly clientSignal: AbortSignal,
  ) {
    this.endAt = performance.now() + policy.totalTimeoutSeconds * 1_000;
    this.queryEndAt = this.endAt - policy.summaryReserveSeconds * 1_000;
    this.signal = AbortSignal.any([
      clientSignal,
      AbortSignal.timeout(this.remaining(this.endAt)),
    ]);
    this.modelSignal = this.signal;
  }

  private remaining(deadline: number) {
    return Math.max(0, Math.ceil(deadline - performance.now()));
  }

  get stepNumber() {
    return this.modelSteps;
  }

  recordCompletedStep(toolCalls: number, previousReadCalls: boolean) {
    this.completedSteps += 1;
    this.sdkToolCalls += toolCalls;
    if (
      previousReadCalls &&
      this.lastStepUsableResults === this.usableResults
    ) {
      this.stagnantSteps += 1;
    } else {
      this.stagnantSteps = 0;
    }
    this.lastStepUsableResults = this.usableResults;
  }

  startStep(stepNumber: number): SummaryReason | undefined {
    let reason: SummaryReason | undefined;
    if (this.stagnantSteps >= this.policy.maxRepeatedToolCalls)
      reason = "no_progress";
    else if (this.executions >= this.policy.maxToolCalls) reason = "call_limit";
    else if (this.remaining(this.queryEndAt) === 0) reason = "query_deadline";
    else if (stepNumber >= this.policy.maxSteps - 1) reason = "step_limit";
    this.beginModelStep(reason);
    return reason;
  }

  beginModelStep(reason?: SummaryReason) {
    this.signal.throwIfAborted();
    this.modelSteps += 1;
    this.summaryReason = reason;
    this.summarizing = reason !== undefined;
    const phaseEndAt = this.summarizing ? this.endAt : this.queryEndAt;
    this.stepDeadline = Math.min(
      phaseEndAt,
      performance.now() + this.policy.stepTimeoutSeconds * 1_000,
    );
    this.modelSignal = AbortSignal.any([
      this.signal,
      AbortSignal.timeout(this.remaining(this.stepDeadline)),
    ]);
  }

  canRecoverModelTimeout() {
    return (
      !this.summarizing &&
      this.modelSteps < this.policy.maxSteps &&
      !this.signal.aborted &&
      this.modelSignal.aborted
    );
  }

  toolWindow() {
    return this.summarizing
      ? 0
      : this.remaining(Math.min(this.queryEndAt, this.stepDeadline));
  }

  recordLogicalCall() {
    this.logicalCalls += 1;
    // Also bound the number of processed read requests when all of them reuse evidence.
    return this.logicalCalls <= this.policy.maxToolCalls + this.policy.maxSteps;
  }

  claimExecution() {
    if (this.executions >= this.policy.maxToolCalls) return false;
    this.executions += 1;
    return true;
  }

  recordSuccess(usable: boolean) {
    this.successes += 1;
    if (usable) this.usableResults += 1;
  }

  recordReuse() {
    this.cached += 1;
  }

  recordSkip() {
    this.skipped += 1;
  }

  statistics() {
    return {
      modelSteps: this.modelSteps,
      completedModelSteps: this.completedSteps,
      sdkToolCalls: this.sdkToolCalls,
      logicalToolCalls: this.logicalCalls,
      executedToolCalls: this.executions,
      successfulToolCalls: this.successes,
      usableToolResults: this.usableResults,
      reusedToolCalls: this.cached,
      skippedToolCalls: this.skipped,
      summaryReason: this.summaryReason,
    };
  }
}
