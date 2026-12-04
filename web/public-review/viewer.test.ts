import { afterEach, describe, expect, it, vi } from "vitest";
import { ReviewViewerController, threadsForSection } from "./viewer";

function jsonResponse(status: number, body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

describe("public-review viewer controller", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("handles passcode gate, unlock, nickname prompt, comment creation, and threaded replies", async () => {
    const fetchMock = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(200, {
        status: "passcode_required",
        requires_passcode: true,
        unlocked: false,
        viewer: { display_name: "", has_name: false },
      }))
      .mockResolvedValueOnce(jsonResponse(403, { code: "invalid_passcode", error: "Incorrect passcode" }))
      .mockResolvedValueOnce(jsonResponse(200, { unlocked: true }))
      .mockResolvedValueOnce(jsonResponse(200, {
        status: "active",
        requires_passcode: true,
        unlocked: true,
        locked: false,
        review: {
          id: "snap-1",
          title: "Spec",
          markdown: "# Heading\n\nParagraph",
          locked: false,
          expires_at: null,
          created_at: "2026-12-04T09:00:00Z",
          assets: [],
        },
        comments: [],
        viewer: { display_name: "", has_name: false },
      }))
      .mockResolvedValueOnce(jsonResponse(200, { viewer: { display_name: "Alice", has_name: true } }))
      .mockResolvedValueOnce(jsonResponse(201, {
        comment: {
          id: "c1",
          parent_id: null,
          section_key: "sec-1",
          author_name: "Alice",
          body: "Needs detail",
          is_mine: true,
          created_at: "2026-12-04T09:05:00Z",
        },
        viewer: { display_name: "Alice", has_name: true },
      }));

    vi.stubGlobal("fetch", fetchMock);
    const states: string[] = [];
    const ctrl = new ReviewViewerController("tok12345678901234567890", (s) => states.push(s.phase));

    await ctrl.load();
    expect(ctrl.state.phase).toBe("passcode");

    await ctrl.unlock("wrong");
    expect(ctrl.state.phase).toBe("passcode");
    expect(ctrl.state.errorCode).toBe("invalid_passcode");

    await ctrl.unlock("right-pass");
    expect(ctrl.state.phase).toBe("ready");
    expect(ctrl.state.review?.title).toBe("Spec");

    // Submitting comment without nickname opens nickname modal and stores pending comment
    const ok = await ctrl.submitComment("sec-1", "Needs detail", null);
    expect(ok).toBe(false);
    expect(ctrl.state.nicknamePrompt.open).toBe(true);

    // Saving nickname posts the pending comment automatically
    await ctrl.saveNickname("Alice");
    expect(ctrl.state.viewer.display_name).toBe("Alice");
    expect(ctrl.state.comments).toHaveLength(1);
    expect(ctrl.state.comments[0].body).toBe("Needs detail");
  });

  it("handles expired and revoked statuses cleanly", async () => {
    vi.stubGlobal("fetch", vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResponse(410, { code: "expired", error: "expired" }))
      .mockResolvedValueOnce(jsonResponse(410, { code: "revoked", error: "revoked" })));

    const ctrl = new ReviewViewerController("tok12345678901234567890", () => {});
    await ctrl.load();
    expect(ctrl.state.phase).toBe("expired");
    await ctrl.load();
    expect(ctrl.state.phase).toBe("revoked");
  });

  it("groups floor-within-floor threaded replies chronologically", () => {
    const threads = threadsForSection([
      { id: "c1", parent_id: null, section_key: "sec-1", author_name: "A", body: "root 1", is_mine: false, created_at: "2026-12-04T09:00:00Z" },
      { id: "c2", parent_id: "c1", section_key: "sec-1", author_name: "B", body: "reply 1", is_mine: false, created_at: "2026-12-04T09:01:00Z" },
      { id: "c3", parent_id: "c2", section_key: "sec-1", author_name: "A", body: "nested reply", is_mine: true, created_at: "2026-12-04T09:02:00Z" },
      { id: "c4", parent_id: null, section_key: "sec-2", author_name: "C", body: "other sec", is_mine: false, created_at: "2026-12-04T09:03:00Z" },
    ], "sec-1");

    expect(threads).toHaveLength(1);
    expect(threads[0].comment.id).toBe("c1");
    expect(threads[0].replies.map((r) => r.id)).toEqual(["c2", "c3"]);
  });
});
