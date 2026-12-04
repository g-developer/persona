import {
  createPublicComment,
  fetchPublicReview,
  ReviewApiError,
  unlockPublicReview,
  updatePublicProfile,
  type PublicReviewPayload,
  type ReviewCommentItem,
  type ReviewDocumentData,
  type ReviewViewerInfo,
} from "./api";

export type ViewerPhase =
  | "loading"
  | "passcode"
  | "ready"
  | "expired"
  | "revoked"
  | "unavailable"
  | "error";

export interface ReviewViewerState {
  phase: ViewerPhase;
  busy: boolean;
  errorCode: string;
  review: ReviewDocumentData | null;
  comments: ReviewCommentItem[];
  viewer: ReviewViewerInfo;
  activeSection: string | null;
  replyToId: string | null;
  nicknamePrompt: { open: boolean; pendingSubmit?: { sectionKey: string; parentId: string | null; body: string } };
}

export class ReviewViewerController {
  state: ReviewViewerState = {
    phase: "loading",
    busy: false,
    errorCode: "",
    review: null,
    comments: [],
    viewer: { display_name: "", has_name: false },
    activeSection: null,
    replyToId: null,
    nicknamePrompt: { open: false },
  };

  constructor(
    private readonly token: string,
    private readonly onChange: (state: ReviewViewerState) => void,
  ) {}

  private emit() {
    this.onChange({ ...this.state });
  }

  async load(): Promise<void> {
    if (!this.token) {
      this.state.phase = "unavailable";
      this.emit();
      return;
    }
    this.state.busy = true;
    this.state.errorCode = "";
    this.emit();
    try {
      const payload = await fetchPublicReview(this.token);
      this.applyPayload(payload);
    } catch (err) {
      this.applyError(err);
    } finally {
      this.state.busy = false;
      this.emit();
    }
  }

  private applyPayload(payload: PublicReviewPayload) {
    this.state.viewer = payload.viewer ?? { display_name: "", has_name: false };
    if (payload.status === "passcode_required" || !payload.unlocked) {
      this.state.phase = "passcode";
      this.state.review = null;
      this.state.comments = [];
      return;
    }
    this.state.phase = "ready";
    this.state.review = payload.review ?? null;
    this.state.comments = payload.comments ?? [];
    if (!this.state.activeSection && this.state.comments.length > 0) {
      this.state.activeSection = this.state.comments[0].section_key;
    }
  }

  private applyError(err: unknown) {
    if (err instanceof ReviewApiError) {
      if (err.code === "expired") {
        this.state.phase = "expired";
      } else if (err.code === "revoked") {
        this.state.phase = "revoked";
      } else if (err.code === "not_found" || err.status === 404) {
        this.state.phase = "unavailable";
      } else if (err.code === "invalid_passcode" || err.code === "rate_limited") {
        this.state.errorCode = err.code;
      } else {
        this.state.phase = "error";
        this.state.errorCode = err.code;
      }
      return;
    }
    this.state.phase = "error";
    this.state.errorCode = "network_error";
  }

  async unlock(passcode: string): Promise<void> {
    if (!passcode || this.state.busy) return;
    this.state.busy = true;
    this.state.errorCode = "";
    this.emit();
    try {
      await unlockPublicReview(this.token, passcode);
      const payload = await fetchPublicReview(this.token);
      this.applyPayload(payload);
    } catch (err) {
      this.applyError(err);
    } finally {
      this.state.busy = false;
      this.emit();
    }
  }

  selectSection(sectionKey: string | null) {
    this.state.activeSection = sectionKey;
    this.state.replyToId = null;
    this.state.errorCode = "";
    this.emit();
  }

  setReplyTo(commentId: string | null) {
    this.state.replyToId = commentId;
    this.emit();
  }

  openNicknameModal(pending?: { sectionKey: string; parentId: string | null; body: string }) {
    this.state.nicknamePrompt = { open: true, pendingSubmit: pending };
    this.emit();
  }

  closeNicknameModal() {
    this.state.nicknamePrompt = { open: false };
    this.emit();
  }

  async saveNickname(name: string): Promise<void> {
    const trimmed = name.trim();
    if (!trimmed || this.state.busy) return;
    const pending = this.state.nicknamePrompt.pendingSubmit;
    this.state.busy = true;
    this.state.errorCode = "";
    this.emit();
    try {
      const { viewer } = await updatePublicProfile(this.token, trimmed);
      this.state.viewer = viewer;
      this.state.comments = this.state.comments.map((c) => (c.is_mine ? { ...c, author_name: viewer.display_name } : c));
      this.state.nicknamePrompt = { open: false };
      if (pending) {
        const res = await createPublicComment(this.token, {
          section_key: pending.sectionKey,
          parent_id: pending.parentId,
          body: pending.body,
          display_name: viewer.display_name,
        });
        this.state.comments = [...this.state.comments, res.comment];
        this.state.replyToId = null;
      }
    } catch (err) {
      this.applyError(err);
    } finally {
      this.state.busy = false;
      this.emit();
    }
  }

  async submitComment(sectionKey: string, body: string, parentId: string | null): Promise<boolean> {
    const trimmed = body.trim();
    if (!trimmed || this.state.busy || this.state.review?.locked) return false;
    if (!this.state.viewer.has_name) {
      this.openNicknameModal({ sectionKey, parentId, body: trimmed });
      return false;
    }
    this.state.busy = true;
    this.state.errorCode = "";
    this.emit();
    try {
      const res = await createPublicComment(this.token, {
        section_key: sectionKey,
        parent_id: parentId,
        body: trimmed,
      });
      this.state.viewer = res.viewer;
      this.state.comments = [...this.state.comments, res.comment];
      this.state.replyToId = null;
      return true;
    } catch (err) {
      if (err instanceof ReviewApiError && err.code === "display_name_required") {
        this.openNicknameModal({ sectionKey, parentId, body: trimmed });
      } else if (err instanceof ReviewApiError && err.code === "locked") {
        if (this.state.review) this.state.review = { ...this.state.review, locked: true };
        this.state.errorCode = "locked";
      } else {
        this.applyError(err);
      }
      return false;
    } finally {
      this.state.busy = false;
      this.emit();
    }
  }
}

export interface CommentThreadNode {
  comment: ReviewCommentItem;
  replies: ReviewCommentItem[];
}

/** Groups comments for a given section into chronological top-level threads + replies. */
export function threadsForSection(comments: ReviewCommentItem[], sectionKey: string): CommentThreadNode[] {
  const bySection = comments.filter((c) => c.section_key === sectionKey);
  const byId = new Map<string, ReviewCommentItem>();
  for (const c of bySection) byId.set(c.id, c);

  const rootOf = (c: ReviewCommentItem): string => {
    let cur: ReviewCommentItem | undefined = c;
    const seen = new Set<string>();
    while (cur?.parent_id && byId.has(cur.parent_id) && !seen.has(cur.id)) {
      seen.add(cur.id);
      cur = byId.get(cur.parent_id);
    }
    return cur?.id ?? c.id;
  };

  const roots: CommentThreadNode[] = [];
  const rootMap = new Map<string, CommentThreadNode>();
  for (const c of bySection) {
    if (!c.parent_id || !byId.has(c.parent_id)) {
      const node: CommentThreadNode = { comment: c, replies: [] };
      roots.push(node);
      rootMap.set(c.id, node);
    }
  }
  for (const c of bySection) {
    if (c.parent_id && byId.has(c.parent_id)) {
      const rId = rootOf(c);
      rootMap.get(rId)?.replies.push(c);
    }
  }
  return roots;
}
