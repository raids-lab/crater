const maximumToolResultBytes = 48 * 1_024 - 512;
const itemResultMetadata = [
  "page",
  "pageSize",
  "total",
  "hasMore",
  "source",
  "observedAt",
  "status",
  "scope",
  "statuses",
  "jobName",
  "windowSeconds",
  "sampling",
  "unobservedNodes",
  "jobLookupLimited",
] as const;

export interface ToolEvidence {
  dataAvailability: "complete" | "partial" | "unavailable";
  data: unknown;
}

export function boundToolEvidence(data: unknown): ToolEvidence {
  if (data === undefined || data === null)
    return { dataAvailability: "unavailable", data: null };
  const record = isRecord(data) ? data : undefined;
  const unavailable =
    record?.status === "unavailable" ||
    (record?.status === "partial-error" && record.succeeded === 0);
  if (sizeOf(data) <= maximumToolResultBytes) {
    if (unavailable) return { dataAvailability: "unavailable", data };
    if (
      record?.truncated === true ||
      record?.status === "partial" ||
      record?.status === "partial-error"
    )
      return { dataAvailability: "partial", data };
    return { dataAvailability: "complete", data };
  }
  const compacted = compactResult(data);
  if (compacted !== undefined && sizeOf(compacted) <= maximumToolResultBytes) {
    return {
      dataAvailability:
        unavailable ||
        (compacted.retainedItemCount === 0 &&
          compacted.omittedItemCount !== 0 &&
          !("pending" in compacted && "admitted" in compacted))
          ? "unavailable"
          : "partial",
      data: compacted,
    };
  }
  return {
    dataAvailability: "unavailable",
    data: {
      truncated: true,
      notice: "The result exceeded the tool result limit. Narrow the query.",
    },
  };
}

export function boundToolResult(data: unknown): unknown {
  return boundToolEvidence(data).data;
}

function sizeOf(data: unknown) {
  return Buffer.byteLength(JSON.stringify(data), "utf8");
}

function compactResult(data: unknown): Record<string, unknown> | undefined {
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
  // Keep complete JSON records and disclose any omissions.
  const queue =
    isRecord(data) &&
    Array.isArray(data.jobs) &&
    typeof data.pending === "number" &&
    typeof data.admitted === "number";
  const itemsKey = queue ? "jobs" : "items";
  const values = isRecord(data) ? data[itemsKey] : data;
  if (!Array.isArray(values)) return undefined;
  const metadataKeys = queue
    ? [
        ...itemResultMetadata,
        "accountId",
        "mine",
        "pending",
        "admitted",
        "detailsLimited",
        "reasonsAvailable",
      ]
    : itemResultMetadata;
  const metadata = isRecord(data)
    ? Object.fromEntries(
        metadataKeys.flatMap((key) => {
          const value = data[key];
          return value !== undefined && sizeOf(value) <= 2_048
            ? [[key, value]]
            : [];
        }),
      )
    : {};
  const items: unknown[] = [];
  const result = {
    ...metadata,
    ...(Array.isArray(data)
      ? { total: values.length, omitted: values.length }
      : {}),
    [itemsKey]: items,
    originalItemCount: values.length,
    retainedItemCount: 0,
    omittedItemCount: values.length,
    truncated: true,
    notice:
      "Some records were omitted. Narrow the query or request a smaller page to recover details.",
  };
  let bytes = sizeOf(result) + String(values.length).length;
  for (const item of values) {
    const size = sizeOf(item) + Number(items.length > 0);
    if (bytes + size > maximumToolResultBytes) break;
    items.push(item);
    bytes += size;
  }
  result.retainedItemCount = items.length;
  result.omittedItemCount = values.length - items.length;
  if (Array.isArray(data)) result.omitted = result.omittedItemCount;
  return result;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function compactDiagnostic(
  data: Record<string, unknown>,
  budget: number,
): Record<string, unknown> {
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
