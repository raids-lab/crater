const maximumToolResultBytes = 48 * 1_024;

export function boundToolResult(data: unknown): unknown {
  if (
    Buffer.byteLength(JSON.stringify(data), "utf8") <= maximumToolResultBytes
  ) {
    return data;
  }
  if (isRecord(data) && Array.isArray(data.results)) {
    const budget = Math.floor(
      (maximumToolResultBytes - 2_048) / Math.max(1, data.results.length),
    );
    return {
      ...data,
      truncated: true,
      notice:
        "Diagnostic details were shortened. Every selected job is retained; query its jobName again for full evidence.",
      results: data.results.map((result: unknown) =>
        isRecord(result) && isRecord(result.data)
          ? { ...result, data: compactDiagnostic(result.data, budget) }
          : result,
      ),
    };
  }
  if (isRecord(data) && isRecord(data.job))
    return compactDiagnostic(data, maximumToolResultBytes);
  // Keep complete JSON items and disclose omissions instead of clipping raw JSON.
  if (Array.isArray(data)) {
    const items: unknown[] = [];
    let bytes = 512;
    for (const item of data) {
      const size = Buffer.byteLength(JSON.stringify(item), "utf8") + 1;
      if (bytes + size > maximumToolResultBytes) break;
      items.push(item);
      bytes += size;
    }
    return {
      items,
      total: data.length,
      omitted: data.length - items.length,
      truncated: true,
      notice:
        "Partial result only. Do not infer that omitted records do not exist. Query a specific object for details.",
    };
  }
  return {
    truncated: true,
    notice:
      "Result exceeds the tool budget. Narrow the query or request fewer records; no complete result is available.",
  };
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function compactDiagnostic(
  data: Record<string, unknown>,
  budget: number,
): unknown {
  if (Buffer.byteLength(JSON.stringify(data), "utf8") <= budget) return data;
  const text = (value: unknown, maximum = 256) =>
    typeof value === "string" ? value.slice(0, maximum) : undefined;
  const job = isRecord(data.job) ? data.job : {};
  const findings = Array.isArray(data.findings) ? data.findings : [];
  const result: Record<string, unknown> = {
    truncated: true,
    notice: "Details shortened; use job.jobName to request full evidence.",
    observedAt: data.observedAt,
    job: {
      name: text(job.name),
      jobName: text(job.jobName),
      status: text(job.status),
      jobType: text(job.jobType),
    },
    findings: findings.filter(isRecord).map((finding) => ({
      code: text(finding.code, 80),
      confidence: text(finding.confidence, 32),
      evidence: Array.isArray(finding.evidence)
        ? finding.evidence.slice(0, 1).map((item) => text(item, 160))
        : [],
    })),
    warnings: Array.isArray(data.warnings)
      ? data.warnings.slice(0, 4).map((item) => text(item, 160))
      : [],
    events: Array.isArray(data.events)
      ? data.events
          .slice(0, 2)
          .filter(isRecord)
          .map((event) => ({
            reason: text(event.reason, 80),
            message: text(event.message, 256),
          }))
      : [],
    terminations: Array.isArray(data.terminations)
      ? data.terminations
          .slice(0, 2)
          .filter(isRecord)
          .map((state) => ({
            reason: text(state.reason, 80),
            exitCode: state.exitCode,
          }))
      : [],
  };
  if (Buffer.byteLength(JSON.stringify(result), "utf8") > budget) {
    delete result.events;
    delete result.terminations;
    result.findings = findings.filter(isRecord).map((finding) => ({
      code: text(finding.code, 80),
      confidence: text(finding.confidence, 32),
    }));
  }
  return result;
}
