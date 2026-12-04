import { getToken } from "../lib/api";
import { BASE } from "../lib/base";
import { currentLanguage } from "../i18n";

export interface ReviewAssetUpload {
  original_ref: string;
  filename: string;
  mime_type: string;
  data_base64: string;
}

export interface ReviewSnapshotSummary {
  id: string;
  token_preview: string;
  title: string;
  source_machine?: string;
  source_session?: string;
  source_item_id?: string;
  has_passcode: boolean;
  locked: boolean;
  status: "active" | "locked" | "expired" | "revoked";
  expires_at: string | null;
  revoked_at: string | null;
  created_at: string;
  updated_at: string;
  comment_count: number;
  asset_count: number;
}

export interface ReviewSnapshotDetail extends ReviewSnapshotSummary {
  markdown: string;
}

export interface ReviewAssetInfo {
  id: string;
  original_ref: string;
  filename: string;
  mime_type: string;
  size_bytes: number;
}

export interface ReviewExternalComment {
  id: string;
  parent_id: string | null;
  section_key: string;
  author_name: string;
  body: string;
  created_at: string;
}

export class ReviewShareError extends Error {
  constructor(readonly code: string, readonly status = 0) {
    super(code);
  }
}

async function requestReviewAPI<T>(path: string, method = "GET", body?: unknown): Promise<T> {
  const token = getToken();
  const res = await fetch(`${BASE}/api/v1${path}`, {
    method,
    cache: "no-store",
    headers: {
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      "Accept-Language": currentLanguage(),
      Accept: "application/json",
      ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
    },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  let data: Record<string, unknown> = {};
  try {
    data = (await res.json()) as Record<string, unknown>;
  } catch {
    throw new ReviewShareError("invalid_response", res.status);
  }
  if (!res.ok) {
    throw new ReviewShareError(typeof data.code === "string" ? data.code : "request_failed", res.status);
  }
  return data as T;
}

export function createReviewShare(payload: {
  title: string;
  markdown: string;
  source_machine?: string;
  source_session?: string;
  source_item_id?: string;
  passcode?: string;
  expires_in_hours?: number;
  confirmed: boolean;
  assets: ReviewAssetUpload[];
}): Promise<{ review: ReviewSnapshotSummary; public_url: string }> {
  return requestReviewAPI("/review-shares", "POST", payload);
}

export function listReviewShares(filter?: { source_machine?: string; source_session?: string }): Promise<{ reviews: ReviewSnapshotSummary[] }> {
  const q = new URLSearchParams();
  if (filter?.source_machine) q.set("source_machine", filter.source_machine);
  if (filter?.source_session) q.set("source_session", filter.source_session);
  const qs = q.toString();
  return requestReviewAPI(`/review-shares${qs ? `?${qs}` : ""}`);
}

export function getReviewShare(id: string): Promise<{
  review: ReviewSnapshotDetail;
  assets: ReviewAssetInfo[];
  comments: ReviewExternalComment[];
}> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(id)}`);
}

export function updateReviewShare(
  id: string,
  patch: { locked?: boolean; passcode?: string; clear_passcode?: boolean; title?: string },
): Promise<{ review: ReviewSnapshotSummary }> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(id)}`, "PATCH", patch);
}

export function revokeReviewShare(id: string): Promise<{ review: ReviewSnapshotSummary }> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(id)}`, "DELETE");
}
