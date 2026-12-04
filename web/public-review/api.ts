export interface ReviewAssetMeta {
  id: string;
  original_ref: string;
  filename: string;
  mime_type: string;
  size_bytes: number;
}

export interface ReviewCommentItem {
  id: string;
  parent_id: string | null;
  section_key: string;
  author_name: string;
  body: string;
  is_mine: boolean;
  created_at: string;
}

export interface ReviewViewerInfo {
  display_name: string;
  has_name: boolean;
}

export interface ReviewDocumentData {
  id: string;
  title: string;
  markdown: string;
  locked: boolean;
  expires_at: string | null;
  created_at: string;
  assets: ReviewAssetMeta[];
}

export interface PublicReviewPayload {
  status: "active" | "locked" | "passcode_required";
  requires_passcode: boolean;
  unlocked: boolean;
  locked?: boolean;
  review?: ReviewDocumentData;
  comments?: ReviewCommentItem[];
  viewer: ReviewViewerInfo;
}

export class ReviewApiError extends Error {
  constructor(
    readonly code: string,
    readonly status: number,
    readonly retryAfterSeconds = 0,
  ) {
    super(code);
  }
}

export function reviewAssetURL(token: string, assetId: string): string {
  return `/api/public/reviews/${encodeURIComponent(token)}/assets/${encodeURIComponent(assetId)}`;
}

async function callPublicReview<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    credentials: "same-origin",
    cache: "no-store",
    redirect: "error",
    headers: {
      Accept: "application/json",
      ...(init?.body ? { "Content-Type": "application/json" } : {}),
      ...(init?.headers ?? {}),
    },
  });
  const retryAfter = Number(res.headers.get("Retry-After") ?? "0") || 0;
  let data: Record<string, unknown> = {};
  try {
    data = (await res.json()) as Record<string, unknown>;
  } catch {
    throw new ReviewApiError("invalid_response", res.status, retryAfter);
  }
  if (!res.ok) {
    throw new ReviewApiError(typeof data.code === "string" ? data.code : "request_failed", res.status, retryAfter);
  }
  return data as T;
}

export function fetchPublicReview(token: string): Promise<PublicReviewPayload> {
  return callPublicReview<PublicReviewPayload>(`/api/public/reviews/${encodeURIComponent(token)}`);
}

export function unlockPublicReview(token: string, passcode: string): Promise<{ unlocked: boolean }> {
  return callPublicReview<{ unlocked: boolean }>(`/api/public/reviews/${encodeURIComponent(token)}/unlock`, {
    method: "POST",
    body: JSON.stringify({ passcode }),
  });
}

export function updatePublicProfile(token: string, displayName: string): Promise<{ viewer: ReviewViewerInfo }> {
  return callPublicReview<{ viewer: ReviewViewerInfo }>(`/api/public/reviews/${encodeURIComponent(token)}/profile`, {
    method: "POST",
    body: JSON.stringify({ display_name: displayName }),
  });
}

export function createPublicComment(
  token: string,
  payload: { section_key: string; parent_id?: string | null; body: string; display_name?: string },
): Promise<{ comment: ReviewCommentItem; viewer: ReviewViewerInfo }> {
  return callPublicReview<{ comment: ReviewCommentItem; viewer: ReviewViewerInfo }>(
    `/api/public/reviews/${encodeURIComponent(token)}/comments`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
  );
}
