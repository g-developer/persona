// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import {
  htmlFileViewPath,
  isHtmlFilePath,
  resolveRelativeMachinePath,
  rewriteHtmlForSandboxedTab,
} from "./html-tab-preview";

describe("html-tab-preview", () => {
  it("detects HTML file paths", () => {
    expect(isHtmlFilePath("/Users/g_developer/.persona/assistant/daily_report/2026-12-04/report.html")).toBe(true);
    expect(isHtmlFilePath("/tmp/archive/INDEX.HTM?v=1")).toBe(true);
    expect(isHtmlFilePath("/Users/g_developer/.persona/assistant/daily_report/2026-12-04/report.pdf")).toBe(false);
    expect(isHtmlFilePath("src/index.ts")).toBe(false);
  });

  it("resolves POSIX relative hrefs against file directory", () => {
    expect(
      resolveRelativeMachinePath(
        "/Users/g_developer/.persona/assistant/daily_report/index.html",
        "2026-12-04/report.html#chart1",
      ),
    ).toEqual({
      path: "/Users/g_developer/.persona/assistant/daily_report/2026-12-04/report.html",
      hash: "#chart1",
    });

    expect(
      resolveRelativeMachinePath(
        "/Users/g_developer/.persona/assistant/daily_report/2026-12-04/report.html",
        "../index.html",
      ),
    ).toEqual({
      path: "/Users/g_developer/.persona/assistant/daily_report/index.html",
      hash: "",
    });

    expect(resolveRelativeMachinePath("/a/index.html", "#top")).toBeNull();
    expect(resolveRelativeMachinePath("/a/index.html", "https://example.com")).toBeNull();
  });

  it("rewrites multi-page report relative links, downloads, and strips dangerous schemes", () => {
    const raw = `<!DOCTYPE html>
<html>
<head>
  <title>每日复盘</title>
  <base href="https://evil.example/">
  <meta http-equiv="refresh" content="0;url=https://evil.example">
</head>
<body>
  <a id="daily" href="2026-12-04/report.html">Report</a>
  <a id="back" href="../index.html">Archive</a>
  <a id="pdf" href="2026-12-04/report.pdf">PDF</a>
  <a id="sec" href="#chart1">Jump</a>
  <a id="ext" href="https://news.example.com/a">News</a>
  <a id="xss" href="javascript:alert(1)">Bad</a>
</body>
</html>`;
    const out = rewriteHtmlForSandboxedTab(
      raw,
      "m1",
      "/Users/g_developer/.persona/assistant/daily_report/2026-12-04/report.html",
      (p) => `/api/v1/machines/m1/file/download?path=${encodeURIComponent(p)}&inline=1&token=tok`,
    );
    expect(out.title).toBe("每日复盘");
    expect(out.html).not.toContain("<base");
    expect(out.html).not.toContain('http-equiv="refresh"');

    const parsed = new DOMParser().parseFromString(out.html, "text/html");
    expect(parsed.getElementById("daily")?.getAttribute("href")).toBe(
      htmlFileViewPath("m1", "/Users/g_developer/.persona/assistant/daily_report/2026-12-04/2026-12-04/report.html"),
    );
    expect(parsed.getElementById("daily")?.getAttribute("target")).toBe("_top");

    expect(parsed.getElementById("back")?.getAttribute("href")).toBe(
      htmlFileViewPath("m1", "/Users/g_developer/.persona/assistant/daily_report/index.html"),
    );
    expect(parsed.getElementById("back")?.getAttribute("target")).toBe("_top");

    expect(parsed.getElementById("pdf")?.getAttribute("href")).toContain(
      encodeURIComponent("/Users/g_developer/.persona/assistant/daily_report/2026-12-04/2026-12-04/report.pdf"),
    );
    expect(parsed.getElementById("pdf")?.getAttribute("target")).toBe("_blank");
    expect(parsed.getElementById("sec")?.getAttribute("href")).toBe("#chart1");
    expect(parsed.getElementById("ext")?.getAttribute("target")).toBe("_blank");
    expect(parsed.getElementById("xss")?.getAttribute("href")).toBe("#");
  });
});
