// @vitest-environment jsdom
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { setToken } from "../lib/api";
import { defaultReviewTitle, extractLocalReviewAssets, resolveLocalReviewAssets } from "./review-assets";
import { createReviewShare } from "./review-client";
import ReviewShareDialog from "./ReviewShareDialog";

function jsonResp(data: unknown, status = 200) {
  return new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
}

beforeEach(async () => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  await initI18n("en");
  setToken("owner-token-1");
});
afterEach(async () => {
  vi.unstubAllGlobals();
  setToken("");
  await initI18n("zh-Hans");
});

describe("review snapshot assets & owner dialog", () => {
  it("extracts explicit local images/SVGs outside code blocks and derives title", () => {
    const md = [
      "# Architecture Spec",
      "",
      "![diagram](./docs/arch.svg)",
      "[chart](assets/chart.png)",
      "![external](https://example.com/pixel.png)",
      "```md",
      "![ignored](./inside-code.png)",
      "```",
    ].join("\n");

    expect(defaultReviewTitle(md)).toBe("Architecture Spec");
    expect(extractLocalReviewAssets(md, "/repo")).toEqual([
      { originalRef: "./docs/arch.svg", resolvedPath: "/repo/docs/arch.svg", filename: "arch.svg", mimeType: "image/svg+xml" },
      { originalRef: "assets/chart.png", resolvedPath: "/repo/assets/chart.png", filename: "chart.png", mimeType: "image/png" },
    ]);
  });

  it("resolves local assets via machine download endpoint and rejects unconfirmed publish", async () => {
    const svgBytes = new TextEncoder().encode('<svg xmlns="http://www.w3.org/2000/svg"><circle r="5"/></svg>');
    const fetchMock = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(new Response(svgBytes, { status: 200, headers: { "Content-Type": "image/svg+xml" } }));
    vi.stubGlobal("fetch", fetchMock);

    const resolved = await resolveLocalReviewAssets("![d](./arch.svg)", "mac1", "/repo");
    expect(resolved).toHaveLength(1);
    expect(resolved[0].status).toBe("ready");
    expect(atob(resolved[0].dataBase64)).toContain("<svg");

    vi.stubGlobal("fetch", vi.fn<typeof fetch>().mockResolvedValueOnce(jsonResp({ code: "confirmation_required" }, 400)));
    await expect(
      createReviewShare({ title: "T", markdown: "M", confirmed: false, assets: [] }),
    ).rejects.toMatchObject({ code: "confirmation_required" });
  });

  it("requires explicit checkbox confirmation before publishing and renders untrusted framing for comments", async () => {
    const fetchMock = vi.fn<typeof fetch>(async (url, init) => {
      const u = String(url);
      if (u.includes("/file/download")) {
        return new Response(new TextEncoder().encode('<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"/></svg>'), {
          status: 200,
          headers: { "Content-Type": "image/svg+xml" },
        });
      }
      if (u.endsWith("/api/v1/review-shares") && init?.method === "POST") {
        const body = JSON.parse(String(init.body));
        expect(body.confirmed).toBe(true);
        expect(body.assets).toHaveLength(1);
        return jsonResp({
          review: {
            id: "rev-1",
            token_preview: "abcd…wxyz",
            title: body.title,
            has_passcode: false,
            locked: false,
            status: "active",
            expires_at: null,
            revoked_at: null,
            created_at: "2026-12-04T09:00:00Z",
            updated_at: "2026-12-04T09:00:00Z",
            comment_count: 0,
            asset_count: 1,
          },
          public_url: "/r/tok12345678901234567890123",
        }, 201);
      }
      if (u.includes("/api/v1/review-shares?")) {
        return jsonResp({
          reviews: [
            {
              id: "rev-1",
              token_preview: "abcd…wxyz",
              title: "My Proposal",
              has_passcode: false,
              locked: false,
              status: "active",
              expires_at: null,
              revoked_at: null,
              created_at: "2026-12-04T09:00:00Z",
              updated_at: "2026-12-04T09:00:00Z",
              comment_count: 1,
              asset_count: 1,
            },
          ],
        });
      }
      if (u.endsWith("/api/v1/review-shares/rev-1")) {
        return jsonResp({
          review: {
            id: "rev-1",
            token_preview: "abcd…wxyz",
            title: "My Proposal",
            markdown: "# My Proposal",
            has_passcode: false,
            locked: false,
            status: "active",
            expires_at: null,
            revoked_at: null,
            created_at: "2026-12-04T09:00:00Z",
            updated_at: "2026-12-04T09:00:00Z",
            comment_count: 1,
            asset_count: 1,
          },
          assets: [],
          comments: [
            {
              id: "c1",
              parent_id: null,
              section_key: "sec-1",
              author_name: "Visitor",
              body: "Check section 2",
              created_at: "2026-12-04T09:10:00Z",
            },
          ],
        });
      }
      return jsonResp({});
    });
    vi.stubGlobal("fetch", fetchMock);

    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    await act(async () => {
      root.render(
        createElement(ReviewShareDialog, {
          draft: { markdown: "# My Proposal\n\n![d](./diagram.svg)", mid: "mac1", sid: "s1", cwd: "/repo" },
          onClose: () => {},
        }),
      );
    });
    for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });

    const allButtons = () => Array.from(document.body.querySelectorAll("button"));
    const submitBtn = () => allButtons().find((b) => b.textContent === "Publish review snapshot") as HTMLButtonElement;
    expect(submitBtn()).toBeTruthy();
    expect(submitBtn().disabled).toBe(true);

    const checkbox = document.body.querySelector('input[type="checkbox"]') as HTMLInputElement;
    await act(async () => {
      checkbox.click();
    });
    expect(submitBtn().disabled).toBe(false);

    await act(async () => {
      submitBtn().click();
    });
    for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });

    expect(document.body.querySelector("[data-review-share-link]")?.textContent).toContain("/r/tok12345678901234567890123");

    // Navigate to Manage list -> Detail -> verify untrusted warning note
    const manageBtn = allButtons().find((b) => b.textContent === "Snapshots")!;
    await act(async () => {
      manageBtn.click();
    });
    for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
    const viewBtn = Array.from(document.body.querySelectorAll("button")).find((b) => b.textContent === "Manage")!;
    await act(async () => {
      viewBtn.click();
    });
    for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
    expect(document.body.querySelector('[role="note"]')?.textContent).toContain("Untrusted external review input");
    expect(document.body.textContent).toContain("Check section 2");

    await act(async () => root.unmount());
    container.remove();
  });
});
