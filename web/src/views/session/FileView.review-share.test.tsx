// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { setToken } from "../../lib/api";
import type { FileContent } from "../../lib/files";
import { FileView } from "./files/FileView";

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
  for (let i = 0; i < 12; i++) {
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

function publishButton(rootEl: ParentNode): HTMLButtonElement | undefined {
  return [...rootEl.querySelectorAll("button")].find(
    (b) => b.getAttribute("aria-label") === t("review-sharing.action") || b.textContent?.trim() === t("review-sharing.action"),
  );
}

function jsonResp(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  setToken("synthetic-token");
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  setToken("");
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  await initI18n("zh-Hans");
});

describe("FileView external review snapshot button", () => {
  it("shows the publish button for a loaded markdown file and opens ReviewShareDialog with dirName(full) as cwd", async () => {
    const mdPath = "/work/docs/product/blueprint.md";
    const mdText = "# Functional Blueprint\n\n![Architecture](diagrams/v3/arch.svg)\n";
    const assetRequests: Array<{ path: string | null; cwd: string | null }> = [];
    const postedBodies: Array<Record<string, unknown>> = [];

    const mdFile: FileContent = {
      path: mdPath,
      name: "blueprint.md",
      size: mdText.length,
      mime: "text/markdown",
      text: mdText,
      next: 0,
      revision: "r1",
      truncated: false,
      is_dir: false,
    };

    const svgBytes = new TextEncoder().encode('<svg xmlns="http://www.w3.org/2000/svg"><circle r="4"/></svg>');

    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input, init) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/machines/m1/file") {
          const p = u.searchParams.get("path");
          if (p === mdPath) return jsonResp(mdFile);
          if (p === "/work/docs/product/diagrams/v3/arch.svg") {
            return jsonResp({
              path: p,
              name: "arch.svg",
              size: svgBytes.length,
              mime: "image/svg+xml",
              text: '<svg xmlns="http://www.w3.org/2000/svg"><circle r="4"/></svg>',
              truncated: false,
              is_dir: false,
            });
          }
          return jsonResp({ error: "not_found", code: "not_found" }, 404);
        }
        if (u.pathname === "/api/v1/machines/m1/file/download") {
          assetRequests.push({
            path: u.searchParams.get("path"),
            cwd: u.searchParams.get("cwd"),
          });
          return new Response(svgBytes, { status: 200, headers: { "Content-Type": "image/svg+xml" } });
        }
        if (u.pathname === "/api/v1/review-shares" && init?.method === "POST") {
          const body = JSON.parse(String(init.body)) as Record<string, unknown>;
          postedBodies.push(body);
          return jsonResp(
            {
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
            },
            201,
          );
        }
        throw new Error(`unexpected fetch: ${u.pathname}${u.search}`);
      }),
    );

    await act(async () =>
      root.render(
        <FileView mid="m1" sid="s1" path={mdPath} cwd="/work/other-cwd" onClose={() => {}} onOpenPath={() => {}} />,
      ),
    );
    await flush();

    await waitFor(() => Boolean(publishButton(host)));

    const btn = publishButton(host);
    expect(btn).toBeTruthy();

    await act(async () => btn!.click());
    await waitFor(() => Boolean(document.body.querySelector('[role="dialog"]')));
    await waitFor(() => Boolean(document.body.querySelector('[role="dialog"] input[type="checkbox"]:not(:disabled)')));

    const dialog = document.body.querySelector('[role="dialog"]');
    expect(dialog).toBeTruthy();
    expect(dialog!.textContent).toContain(t("review-sharing.title"));
    expect(assetRequests).toContainEqual({
      path: "/work/docs/product/diagrams/v3/arch.svg",
      cwd: "/work/docs/product",
    });

    const ack = dialog!.querySelector<HTMLInputElement>('input[type="checkbox"]');
    expect(ack).toBeTruthy();
    await act(async () => ack!.click());
    await flush();

    const submit = [...dialog!.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.publish"),
    );
    expect(submit).toBeTruthy();
    await act(async () => submit!.click());
    await flush();

    expect(postedBodies).toHaveLength(1);
    expect(postedBodies[0]).toMatchObject({
      title: "Functional Blueprint",
      markdown: mdText,
      source_machine: "m1",
      source_session: "s1",
      confirmed: true,
    });
    expect(postedBodies[0].assets).toEqual([
      expect.objectContaining({
        original_ref: "diagrams/v3/arch.svg",
        filename: "arch.svg",
        mime_type: "image/svg+xml",
      }),
    ]);

    const done = [...dialog!.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("review-sharing.done"),
    );
    expect(done).toBeTruthy();
    await act(async () => done!.click());
    await flush();
    expect(document.body.querySelector('[role="dialog"]')).toBeNull();
  });

  it("hides the publish button for non-markdown, whitespace-only, errored, and readOnly files", async () => {
    const cases: Array<{ path: string; cwd?: string; readOnly?: boolean; response: () => Response }> = [
      {
        path: "/work/src/app.ts",
        cwd: "/work",
        response: () =>
          jsonResp({
            path: "/work/src/app.ts",
            name: "app.ts",
            size: 20,
            mime: "text/typescript",
            text: "export const x = 1;\n",
            next: 0,
            revision: "r1",
            truncated: false,
            is_dir: false,
          } satisfies FileContent),
      },
      {
        path: "/work/docs/empty.md",
        cwd: "/work",
        response: () =>
          jsonResp({
            path: "/work/docs/empty.md",
            name: "empty.md",
            size: 3,
            mime: "text/markdown",
            text: "   \n",
            next: 0,
            revision: "r2",
            truncated: false,
            is_dir: false,
          } satisfies FileContent),
      },
      {
        path: "/work/docs/broken.md",
        cwd: "/work",
        response: () => jsonResp({ error: "read failed", code: "internal" }, 500),
      },
      {
        path: "/work/docs/shared.md",
        cwd: "/work",
        readOnly: true,
        response: () =>
          jsonResp({
            path: "/work/docs/shared.md",
            name: "shared.md",
            size: 16,
            mime: "text/markdown",
            text: "# Shared Notes\n",
            next: 0,
            revision: "r3",
            truncated: false,
            is_dir: false,
          } satisfies FileContent),
      },
    ];

    for (const c of cases) {
      vi.stubGlobal(
        "fetch",
        vi.fn<typeof fetch>(async () => c.response()),
      );
      await act(async () =>
        root.render(
          <FileView
            key={c.path}
            mid="m1"
            sid="s1"
            path={c.path}
            cwd={c.cwd}
            readOnly={c.readOnly}
            onClose={() => {}}
            onOpenPath={() => {}}
          />,
        ),
      );
      await flush();
      expect(publishButton(host), c.path).toBeUndefined();
    }
  });
});
