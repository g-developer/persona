import { useEffect, useSyncExternalStore } from "react";
import { getToken } from "../lib/api";
import { listReviewShares, type ReviewSnapshotSummary } from "./review-client";

const POLL_MS = 45_000;

let unreadTotal = 0;
let listeners = new Set<() => void>();
let inFlight: Promise<void> | null = null;
let mountCount = 0;
let pollTimer: ReturnType<typeof setInterval> | null = null;

function notifyListeners() {
  for (const fn of listeners) fn();
}

export function sumUnreadReviewComments(reviews: readonly ReviewSnapshotSummary[] | undefined): number {
  if (!Array.isArray(reviews)) return 0;
  let total = 0;
  for (const r of reviews) {
    if (r.status === "revoked" || r.status === "expired") continue;
    total += Math.max(0, Number(r.unread_comment_count) || 0);
  }
  return total;
}

export function setReviewsUnreadCount(next: number) {
  const normalized = Math.max(0, Math.floor(next) || 0);
  if (normalized === unreadTotal) return;
  unreadTotal = normalized;
  notifyListeners();
}

export function resetReviewsUnreadForTest() {
  unreadTotal = 0;
  inFlight = null;
  notifyListeners();
}

export async function refreshReviewsUnread(): Promise<void> {
  if (!getToken()) {
    setReviewsUnreadCount(0);
    return;
  }
  if (inFlight) return inFlight;
  inFlight = listReviewShares()
    .then((res) => {
      if (Array.isArray(res?.reviews)) {
        setReviewsUnreadCount(sumUnreadReviewComments(res.reviews));
      }
    })
    .catch(() => {
      // Non-fatal: keep last known badge count across transient network blips.
    })
    .finally(() => {
      inFlight = null;
    });
  return inFlight;
}

function handleVisibilityOrFocus() {
  if (typeof document === "undefined" || document.visibilityState !== "hidden") {
    void refreshReviewsUnread();
  }
}

export function useReviewsUnread(): number {
  const count = useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => {
        listeners.delete(cb);
      };
    },
    () => unreadTotal,
    () => 0,
  );

  useEffect(() => {
    mountCount++;
    if (mountCount === 1) {
      void refreshReviewsUnread();
      if (typeof window !== "undefined") {
        window.addEventListener("focus", handleVisibilityOrFocus);
      }
      if (typeof document !== "undefined") {
        document.addEventListener("visibilitychange", handleVisibilityOrFocus);
      }
      pollTimer = setInterval(() => {
        if (typeof document === "undefined" || document.visibilityState !== "hidden") {
          void refreshReviewsUnread();
        }
      }, POLL_MS);
    }
    return () => {
      mountCount--;
      if (mountCount === 0) {
        if (pollTimer) {
          clearInterval(pollTimer);
          pollTimer = null;
        }
        if (typeof window !== "undefined") {
          window.removeEventListener("focus", handleVisibilityOrFocus);
        }
        if (typeof document !== "undefined") {
          document.removeEventListener("visibilitychange", handleVisibilityOrFocus);
        }
      }
    };
  }, []);

  return count;
}
