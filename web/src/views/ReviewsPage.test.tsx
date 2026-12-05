// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../i18n";
import { setToken } from "../lib/api";
import { resetReviewsUnreadForTest } from "../sharing/review-unread";
import { ReviewsPage } from "./ReviewsPage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

const flush = async () => {
  for (let i = 0; i < 10; i++) {
    await act(async () => {
      await Promise.resolve();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
  }
};

const waitFor = async (predicate: () => boolean, timeoutMs = 3000) => {
  const deadline = Date.now() + timeoutMs;
  while (!predicate() && Date.now() < deadline) {
    await act(async () => {
      await Promise.resolve();
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
  }
  await flush();
};

function jsonResp(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("zh-Hans");
  setToken("synthetic-token");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  setToken("");
  resetReviewsUnreadForTest();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("ReviewsPage Review Center Workspace", () => {
  it("renders threads with recovered section labels, supports owner reply, resolution update, and ledger view", async () => {
    const replyRequests: Array<Record<string, unknown>> = [];
    const resolutionRequests: Array<Record<string, unknown>> = [];

    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input, init) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/review-shares" && (!init?.method || init.method === "GET")) {
          return jsonResp({
            reviews: [
              {
                id: "rev_1",
                token_preview: "ZYE…NcQ",
                title: "功能蓝图 v3.1",
                source_machine: "m1",
                source_session: "conv-md",
                source_item_id: "/docs/blueprint.md",
                has_passcode: false,
                locked: false,
                status: "active",
                expires_at: null,
                revoked_at: null,
                created_at: "2026-12-05T02:23:02Z",
                updated_at: "2026-12-05T02:23:02Z",
                comment_count: 1,
                unread_comment_count: 1,
                open_comment_count: 1,
                resolved_comment_count: 0,
                asset_count: 0,
              },
            ],
          });
        }
        if (u.pathname === "/api/v1/review-shares/rev_1" && (!init?.method || init.method === "GET")) {
          return jsonResp({
            review: {
              id: "rev_1",
              token_preview: "ZYE…NcQ",
              title: "功能蓝图 v3.1",
              markdown: "# 功能蓝图 v3.1\n\n## 七、平台硬底线\n\n仅保留收盘数据口径。\n",
              source_machine: "m1",
              source_session: "conv-md",
              source_item_id: "/docs/blueprint.md",
              has_passcode: false,
              locked: false,
              status: "active",
              expires_at: null,
              revoked_at: null,
              created_at: "2026-12-05T02:23:02Z",
              updated_at: "2026-12-05T02:23:02Z",
              comment_count: 1,
              unread_comment_count: 1,
              open_comment_count: 1,
              resolved_comment_count: 0,
              asset_count: 0,
            },
            assets: [],
            invites: [],
            section_titles: { "sec-2": "七、平台硬底线" },
            comments: [
              {
                id: "cmt_1",
                parent_id: null,
                section_key: "sec-99",
                section_label: "七、平台硬底线",
                author_name: "zyc",
                author_role: "reviewer",
                visibility: "public",
                resolution_status: "open",
                body: "我们应该只会记录收盘数据吧？",
                quote_text: "收盘数据口径",
                created_at: "2026-12-05T02:27:03Z",
              },
            ],
            events: [],
          });
        }
        if (u.pathname === "/api/v1/review-shares/rev_1/seen" && init?.method === "POST") {
          return jsonResp({ review: { id: "rev_1", unread_comment_count: 0 } });
        }
        if (u.pathname === "/api/v1/review-shares/rev_1/comments" && init?.method === "POST") {
          const parsed = JSON.parse(String(init.body)) as Record<string, unknown>;
          replyRequests.push(parsed);
          return jsonResp({
            comment: {
              id: "cmt_reply_1",
              parent_id: parsed.parent_id,
              section_key: parsed.section_key,
              author_name: "作者",
              author_role: "owner",
              visibility: parsed.visibility,
              body: parsed.body,
              created_at: "2026-12-05T03:00:00Z",
            },
          }, 201);
        }
        if (u.pathname === "/api/v1/review-shares/rev_1/comments/cmt_1/resolution" && init?.method === "PATCH") {
          const parsed = JSON.parse(String(init.body)) as Record<string, unknown>;
          resolutionRequests.push(parsed);
          return jsonResp({
            comment: {
              id: "cmt_1",
              parent_id: null,
              section_key: "sec-99",
              section_label: "七、平台硬底线",
              author_name: "zyc",
              author_role: "reviewer",
              visibility: "public",
              resolution_status: parsed.resolution_status,
              resolution_note: parsed.resolution_note,
              body: "我们应该只会记录收盘数据吧？",
              quote_text: "收盘数据口径",
              created_at: "2026-12-05T02:27:03Z",
            },
            event: {
              id: "ev_1",
              snapshot_id: "rev_1",
              comment_id: "cmt_1",
              actor_role: "owner",
              actor_name: "作者",
              event_kind: "status_change",
              from_status: "open",
              to_status: String(parsed.resolution_status),
              note: String(parsed.resolution_note ?? ""),
              created_at: "2026-12-05T03:01:00Z",
            },
          });
        }
        return jsonResp({});
      }),
    );

    await act(async () => root.render(<ReviewsPage selectedId="rev_1" onToggleSidebar={() => {}} />));
    await waitFor(() => Boolean(host.querySelector('[data-review-thread-id="cmt_1"]')));

    const thread = host.querySelector('[data-review-thread-id="cmt_1"]')!;
    expect(thread.textContent).toContain("七、平台硬底线");
    expect(thread.textContent).toContain("我们应该只会记录收盘数据吧？");

    const replyToggleBtn = [...thread.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.reply_action"),
    )!;
    await act(async () => replyToggleBtn.click());

    const replyBox = thread.querySelector("textarea")!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(replyBox, "已确认：全量采用收盘口径。");
      replyBox.dispatchEvent(new Event("input", { bubbles: true }));
      replyBox.dispatchEvent(new Event("change", { bubbles: true }));
    });
    const submitReply = [...thread.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.reply_submit"),
    )!;
    await act(async () => submitReply.click());
    await flush();

    expect(replyRequests).toHaveLength(1);
    expect(replyRequests[0].visibility).toBe("public");
    expect(thread.textContent).toContain("已确认：全量采用收盘口径。");

    const statusBtn = [...thread.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.status_label"),
    )!;
    await act(async () => statusBtn.click());

    const resolvedPillBtn = [...thread.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.status_resolved"),
    )!;
    await act(async () => resolvedPillBtn.click());

    const noteArea = thread.querySelector("textarea")!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(noteArea, "已在 7.1 节删除盘中轮询字样。");
      noteArea.dispatchEvent(new Event("input", { bubbles: true }));
      noteArea.dispatchEvent(new Event("change", { bubbles: true }));
    });

    const saveFixBtn = [...thread.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.save_resolution"),
    )!;
    await act(async () => saveFixBtn.click());
    await flush();

    expect(resolutionRequests).toHaveLength(1);
    expect(resolutionRequests[0].resolution_status).toBe("resolved");
    expect(resolutionRequests[0].resolution_note).toBe("已在 7.1 节删除盘中轮询字样。");

    const ledgerTab = [...host.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("修复记录"),
    )!;
    await act(async () => ledgerTab.click());
    await flush();
    expect(host.textContent).toContain("已在 7.1 节删除盘中轮询字样。");
  });
});
