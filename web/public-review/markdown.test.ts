// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { renderReviewMarkdown, sanitizeLinkHref, sanitizeSvgToElement } from "./markdown";

const blocked = (alt: string) => `blocked:${alt || "unnamed"}`;

describe("public-review markdown & SVG sanitizer", () => {
  it("blocks dangerous link schemes while allowing https/http/anchors", () => {
    expect(sanitizeLinkHref("javascript:alert(1)")).toBeNull();
    expect(sanitizeLinkHref("JAVASCRIPT:alert(1)")).toBeNull();
    expect(sanitizeLinkHref("vbscript:msgbox(1)")).toBeNull();
    expect(sanitizeLinkHref("data:text/html,<script>alert(1)</script>")).toBeNull();
    expect(sanitizeLinkHref("https://example.com/doc")).toBe("https://example.com/doc");
    expect(sanitizeLinkHref("http://example.com/doc")).toBe("http://example.com/doc");
    expect(sanitizeLinkHref("#section-1")).toBe("#section-1");
  });

  it("neutralizes XSS vectors in markdown text and links", () => {
    const md = [
      "# Title",
      "",
      "<script>alert(1)</script>",
      "",
      "<img src=x onerror=alert(1)>",
      "",
      "[bad js](javascript:alert%281%29) and [bad data](data:text/html,%3Cscript%3Ealert(1)%3C/script%3E)",
      "",
      "![tracker](https://evil.example/pixel.png)",
      "",
      "![data pixel](data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+)",
    ].join("\n");

    const sections = renderReviewMarkdown(md, { token: "tok123", assets: [], blockedImageText: blocked });
    const container = document.createElement("div");
    for (const s of sections) container.appendChild(s.element);

    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelectorAll("a").length).toBe(0);
    expect(container.textContent).toContain("<script>alert(1)</script>");
    expect(container.textContent).toContain("<img src=x onerror=alert(1)>");
    expect(container.textContent).toContain("bad js");
    expect(container.textContent).toContain("blocked:tracker");
    expect(container.textContent).toContain("blocked:data pixel");
  });

  it("sanitizes inline SVG by stripping script, foreignObject, event handlers, style, and external hrefs", () => {
    const dirty = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 40" onload="alert(1)" style="background:url(https://evil.example/a)"><script>alert(2)</script><foreignObject width="50" height="20"><div xmlns="http://www.w3.org/1999/xhtml"><img src="x" onerror="alert(3)"/></div></foreignObject><a href="javascript:alert(4)"><rect width="10" height="10" onclick="alert(5)"/></a><circle cx="20" cy="20" r="10" fill="#0285ff"/><use href="https://evil.example/x.svg#y"/></svg>`;
    const svg = sanitizeSvgToElement(dirty);
    expect(svg).not.toBeNull();
    expect(svg!.querySelector("script")).toBeNull();
    expect(svg!.querySelector("foreignObject")).toBeNull();
    expect(svg!.querySelector("a")).toBeNull();
    expect(svg!.hasAttribute("onload")).toBe(false);
    expect(svg!.hasAttribute("style")).toBe(false);
    const circle = svg!.querySelector("circle");
    expect(circle?.getAttribute("fill")).toBe("#0285ff");
    const use = svg!.querySelector("use");
    expect(use?.hasAttribute("href")).toBe(false);
  });

  it("resolves frozen snapshot assets and renders structured markdown with deterministic section keys", () => {
    const md = [
      "# Architecture",
      "",
      "Intro paragraph with **bold**, *italic*, ~~old~~, and `code`.",
      "",
      "![diagram](./arch.svg)",
      "",
      "| Col A | Col B |",
      "| --- | --- |",
      "| 1 | 2 |",
      "",
      "- item one",
      "- item two",
      "",
      "> quoted note",
      "",
      "```ts",
      "const x = 1;",
      "```",
    ].join("\n");

    const sections = renderReviewMarkdown(md, {
      token: "tokXYZ",
      assets: [{ id: "asset-99", original_ref: "./arch.svg", filename: "arch.svg", mime_type: "image/svg+xml", size_bytes: 120 }],
      blockedImageText: blocked,
    });

    expect(sections.map((s) => s.sectionKey)).toEqual(["sec-1", "sec-2", "sec-3", "sec-4", "sec-5", "sec-6", "sec-7"]);
    expect(sections[0].element.tagName).toBe("H1");
    expect(sections[1].element.querySelector("strong")?.textContent).toBe("bold");
    expect(sections[1].element.querySelector("code")?.textContent).toBe("code");
    const img = sections[2].element.querySelector("img");
    expect(img).not.toBeNull();
    expect(img!.getAttribute("src")).toBe("/api/public/reviews/tokXYZ/assets/asset-99");
    expect(sections[3].element.tagName).toBe("TABLE");
    expect(sections[4].element.tagName).toBe("UL");
    expect(sections[5].element.tagName).toBe("BLOCKQUOTE");
    expect(sections[6].element.tagName).toBe("PRE");
  });
});
