const processorUrl = (process.env.FILE_PROCESSOR_URL ?? "http://file-processor:8081").replace(/\/$/, "");
const internalToken = process.env.INTERNAL_PROCESSOR_TOKEN;

export type ProcessJobRequest = {
  jobId: string;
  storagePath: string;
};

export async function startJobProcessing(request: ProcessJobRequest, signal?: AbortSignal): Promise<void> {
  if (!internalToken) {
    throw new Error("INTERNAL_PROCESSOR_TOKEN is required");
  }

  let lastError: unknown;
  for (let attempt = 1; attempt <= 3; attempt++) {
    try {
      const response = await fetch(`${processorUrl}/internal/jobs/process`, {
        method: "POST",
        headers: {
          "content-type": "application/json",
          "x-internal-token": internalToken,
        },
        body: JSON.stringify({ job_id: request.jobId, storage_path: request.storagePath }),
        signal,
      });

      if (response.status === 202) return;
      const body = await response.text().catch(() => "");
      throw new Error(`file-processor returned ${response.status}${body ? `: ${body}` : ""}`);
    } catch (error) {
      lastError = error;
      if (signal?.aborted || attempt === 3) break;
      await new Promise((resolve) => setTimeout(resolve, 250 * 2 ** (attempt - 1)));
    }
  }
  throw lastError instanceof Error ? lastError : new Error("Could not notify file-processor");
}
