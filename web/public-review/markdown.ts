import type { ReviewAssetMeta } from "./api";

export interface RenderedSection {
  sectionKey: string;
  element: HTMLElement;
  label: string;
}

export interface RenderOptions {
  token: string;
  assets: ReviewAssetMeta[];
  blockedImageText: (alt: string) => string;
}

const SVG_NS = "http://www.w3.org/2000/svg";

const ALLOWED_SVG_TAGS = new Set([
  "svg", "g", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon",
  "text", "tspan", "defs", "lineargradient", "radialgradient", "stop",
  "clippath", "mask", "pattern", "marker", "title", "desc", "symbol", "use",
]);

const ALLOWED_SVG_ATTRS = new Set([
  "viewbox", "width", "height", "x", "y", "x1", "y1", "x2", "y2",
  "cx", "cy", "r", "rx", "ry", "d", "points", "transform",
  "fill", "fill-opacity", "fill-rule", "stroke", "stroke-width", "stroke-opacity",
  "stroke-linecap", "stroke-linejoin", "stroke-dasharray", "opacity", "id",
  "preserveaspectratio", "offset", "stop-color", "stop-opacity",
  "gradientunits", "gradienttransform", "patternunits",
  "clip-path", "mask", "marker-start", "marker-mid", "marker-end",
  "markerwidth", "markerheight", "refx", "refy", "orient",
  "font-family", "font-size", "font-weight", "text-anchor",
  "dominant-baseline", "dx", "dy", "textlength",
  "href", "xlink:href", "role", "aria-label",
]);

function isSafeSvgValue(attr: string, val: string): boolean {
  const lower = val.trim().toLowerCase();
  if (lower.includes("javascript:") || lower.includes("vbscript:") || lower.includes("data:")) {
    return false;
  }
  if (attr === "href" || attr === "xlink:href") {
    return val.trim().startsWith("#");
  }
  if (lower.includes("url(") && !lower.includes("url(#")) {
    return false;
  }
  return true;
}

function cloneSafeSvgNode(src: Element): Element | null {
  const tag = src.localName.toLowerCase();
  if (!ALLOWED_SVG_TAGS.has(tag)) return null;
  const el = document.createElementNS(SVG_NS, tag);
  for (const attr of Array.from(src.attributes)) {
    const name = attr.name.toLowerCase();
    if (name.startsWith("on") || name === "style" || !ALLOWED_SVG_ATTRS.has(name)) continue;
    if (!isSafeSvgValue(name, attr.value)) continue;
    el.setAttribute(attr.name, attr.value);
  }
  for (const child of Array.from(src.childNodes)) {
    if (child.nodeType === Node.TEXT_NODE) {
      el.appendChild(document.createTextNode(child.textContent ?? ""));
    } else if (child.nodeType === Node.ELEMENT_NODE) {
      const cloned = cloneSafeSvgNode(child as Element);
      if (cloned) el.appendChild(cloned);
    }
  }
  return el;
}

/** Parses and sanitizes an untrusted SVG string using XML parsing and an element/attribute allowlist. */
export function sanitizeSvgToElement(rawSvg: string): SVGSVGElement | null {
  if (typeof DOMParser === "undefined") return null;
  try {
    const doc = new DOMParser().parseFromString(rawSvg, "image/svg+xml");
    if (doc.querySelector("parsererror")) return null;
    const root = doc.documentElement;
    if (!root || root.localName.toLowerCase() !== "svg") return null;
    const safe = cloneSafeSvgNode(root);
    return safe as SVGSVGElement | null;
  } catch {
    return null;
  }
}

export function sanitizeLinkHref(raw: string): string | null {
  const trimmed = raw.trim().replace(/^<|>$/g, "");
  if (!trimmed) return null;
  if (trimmed.startsWith("#")) return trimmed;
  try {
    const u = new URL(trimmed);
    if (u.protocol === "http:" || u.protocol === "https:") {
      return u.toString();
    }
    return null;
  } catch {
    return null;
  }
}

function normalizeRefKey(ref: string): string {
  const trimmed = ref.trim().replace(/^<|>$/g, "");
  if (trimmed.startsWith("./")) return trimmed.slice(2);
  return trimmed;
}

function resolveFrozenAsset(src: string, assets: ReviewAssetMeta[]): ReviewAssetMeta | undefined {
  const raw = src.trim().replace(/^<|>$/g, "");
  const norm = normalizeRefKey(raw);
  return assets.find((a) => a.original_ref === raw || normalizeRefKey(a.original_ref) === norm || a.filename === raw);
}

function appendInline(parent: HTMLElement, text: string, opts: RenderOptions): void {
  let i = 0;
  while (i < text.length) {
    // Escaped character
    if (text[i] === "\\" && i + 1 < text.length) {
      parent.appendChild(document.createTextNode(text[i + 1]));
      i += 2;
      continue;
    }
    // Inline code
    if (text[i] === "`") {
      const end = text.indexOf("`", i + 1);
      if (end > i + 1) {
        const code = document.createElement("code");
        code.textContent = text.slice(i + 1, end);
        parent.appendChild(code);
        i = end + 1;
        continue;
      }
    }
    // Image: ![alt](src)
    if (text[i] === "!" && text[i + 1] === "[") {
      const m = /^!\[([^\]]*)\]\(\s*(?:<([^>\n]+)>|([^\s)]+))(?:\s+["'][^"'\n]*["'])?\s*\)/.exec(text.slice(i));
      if (m) {
        const alt = m[1] ?? "";
        const src = (m[2] ?? m[3] ?? "").trim();
        const asset = resolveFrozenAsset(src, opts.assets);
        if (asset) {
          const img = document.createElement("img");
          img.src = `/api/public/reviews/${encodeURIComponent(opts.token)}/assets/${encodeURIComponent(asset.id)}`;
          img.alt = alt || asset.filename;
          img.loading = "lazy";
          parent.appendChild(img);
        } else {
          const span = document.createElement("span");
          span.className = "review-blocked-img";
          span.textContent = opts.blockedImageText(alt);
          parent.appendChild(span);
        }
        i += m[0].length;
        continue;
      }
    }
    // Link: [label](href)
    if (text[i] === "[") {
      const m = /^\[([^\]]+)\]\(\s*(?:<([^>\n]+)>|([^\s)]+))(?:\s+["'][^"'\n]*["'])?\s*\)/.exec(text.slice(i));
      if (m) {
        const label = m[1];
        const rawHref = (m[2] ?? m[3] ?? "").trim();
        const asset = resolveFrozenAsset(rawHref, opts.assets);
        const safeHref = asset
          ? `/api/public/reviews/${encodeURIComponent(opts.token)}/assets/${encodeURIComponent(asset.id)}`
          : sanitizeLinkHref(rawHref);
        if (safeHref) {
          const a = document.createElement("a");
          a.href = safeHref;
          a.textContent = label;
          if (!safeHref.startsWith("#")) {
            a.target = "_blank";
            a.rel = "noopener noreferrer nofollow";
          }
          parent.appendChild(a);
        } else {
          parent.appendChild(document.createTextNode(label));
        }
        i += m[0].length;
        continue;
      }
    }
    // Strong: **...** or __...__
    if (text.startsWith("**", i) || text.startsWith("__", i)) {
      const delim = text.slice(i, i + 2);
      const end = text.indexOf(delim, i + 2);
      if (end > i + 2) {
        const strong = document.createElement("strong");
        appendInline(strong, text.slice(i + 2, end), opts);
        parent.appendChild(strong);
        i = end + 2;
        continue;
      }
    }
    // Strikethrough: ~~...~~
    if (text.startsWith("~~", i)) {
      const end = text.indexOf("~~", i + 2);
      if (end > i + 2) {
        const del = document.createElement("del");
        appendInline(del, text.slice(i + 2, end), opts);
        parent.appendChild(del);
        i = end + 2;
        continue;
      }
    }
    // Emphasis: *...* or _..._
    if ((text[i] === "*" || text[i] === "_") && text[i + 1] !== text[i]) {
      const delim = text[i];
      const end = text.indexOf(delim, i + 1);
      if (end > i + 1) {
        const em = document.createElement("em");
        appendInline(em, text.slice(i + 1, end), opts);
        parent.appendChild(em);
        i = end + 1;
        continue;
      }
    }
    // Plain character run up to next special token
    let next = i + 1;
    while (next < text.length && !"`!*_~[\\".includes(text[next])) next++;
    parent.appendChild(document.createTextNode(text.slice(i, next)));
    i = next;
  }
}

function splitTableRow(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, "").replace(/\|$/, "");
  return trimmed.split("|").map((c) => c.trim());
}

function isTableSeparator(line: string): boolean {
  const cells = splitTableRow(line);
  return cells.length > 0 && cells.every((c) => /^:?-{3,}:?$/.test(c));
}

export function renderReviewMarkdown(markdown: string, opts: RenderOptions): RenderedSection[] {
  const lines = markdown.replace(/\r\n?/g, "\n").split("\n");
  const sections: RenderedSection[] = [];
  let idx = 0;

  const pushSection = (el: HTMLElement, label: string) => {
    const key = `sec-${sections.length + 1}`;
    sections.push({ sectionKey: key, element: el, label: label.slice(0, 80) });
  };

  while (idx < lines.length) {
    const line = lines[idx];
    const trimmed = line.trim();
    if (!trimmed) {
      idx++;
      continue;
    }

    // Fenced code block
    const fenceMatch = /^(`{3,}|~{3,})\s*([^\s`]*)/.exec(trimmed);
    if (fenceMatch) {
      const fence = fenceMatch[1];
      const lang = fenceMatch[2];
      idx++;
      const buf: string[] = [];
      while (idx < lines.length) {
        const cur = lines[idx].trim();
        if (cur.startsWith(fence[0].repeat(fence.length)) && cur.slice(fence.length).replace(new RegExp(`^${fence[0]}+`), "").trim() === "") {
          idx++;
          break;
        }
        buf.push(lines[idx]);
        idx++;
      }
      const pre = document.createElement("pre");
      const code = document.createElement("code");
      if (lang) code.dataset.lang = lang;
      code.textContent = buf.join("\n");
      pre.appendChild(code);
      pushSection(pre, lang ? `code (${lang})` : "code");
      continue;
    }

    // Inline <svg>...</svg> block (strictly sanitized via XML DOMParser + allowlist)
    if (/^<svg\b/i.test(trimmed)) {
      const svgLines = [line];
      let closed = /<\/svg>\s*$/i.test(trimmed);
      idx++;
      while (!closed && idx < lines.length) {
        svgLines.push(lines[idx]);
        if (/<\/svg>\s*$/i.test(lines[idx].trim())) closed = true;
        idx++;
      }
      const safeSvg = sanitizeSvgToElement(svgLines.join("\n"));
      if (safeSvg) {
        const fig = document.createElement("figure");
        fig.appendChild(safeSvg);
        pushSection(fig, "diagram");
      } else {
        const p = document.createElement("p");
        p.textContent = svgLines.join("\n");
        pushSection(p, "svg");
      }
      continue;
    }

    // Horizontal rule
    if (/^(?:-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
      const hr = document.createElement("hr");
      pushSection(hr, "---");
      idx++;
      continue;
    }

    // Heading
    const headingMatch = /^(#{1,6})\s+(.+?)\s*#*$/.exec(trimmed);
    if (headingMatch) {
      const level = headingMatch[1].length;
      const h = document.createElement(`h${level}`);
      appendInline(h, headingMatch[2], opts);
      pushSection(h, headingMatch[2]);
      idx++;
      continue;
    }

    // GFM Table
    if (line.includes("|") && idx + 1 < lines.length && isTableSeparator(lines[idx + 1])) {
      const headers = splitTableRow(line);
      idx += 2;
      const table = document.createElement("table");
      const thead = document.createElement("thead");
      const hrow = document.createElement("tr");
      for (const htext of headers) {
        const th = document.createElement("th");
        appendInline(th, htext, opts);
        hrow.appendChild(th);
      }
      thead.appendChild(hrow);
      table.appendChild(thead);
      const tbody = document.createElement("tbody");
      while (idx < lines.length && lines[idx].includes("|") && lines[idx].trim() !== "") {
        const cells = splitTableRow(lines[idx]);
        const tr = document.createElement("tr");
        for (let c = 0; c < headers.length; c++) {
          const td = document.createElement("td");
          appendInline(td, cells[c] ?? "", opts);
          tr.appendChild(td);
        }
        tbody.appendChild(tr);
        idx++;
      }
      table.appendChild(tbody);
      pushSection(table, headers.join(" | "));
      continue;
    }

    // Blockquote
    if (/^\s*>/.test(line)) {
      const qLines: string[] = [];
      while (idx < lines.length && /^\s*>/.test(lines[idx])) {
        qLines.push(lines[idx].replace(/^\s*>\s?/, ""));
        idx++;
      }
      const bq = document.createElement("blockquote");
      const p = document.createElement("p");
      appendInline(p, qLines.join("\n"), opts);
      bq.appendChild(p);
      pushSection(bq, qLines[0] ?? "quote");
      continue;
    }

    // Unordered or ordered list
    const ulMatch = /^\s*[-*+]\s+(.*)$/.exec(line);
    const olMatch = /^\s*\d{1,9}[.)]\s+(.*)$/.exec(line);
    if (ulMatch || olMatch) {
      const ordered = Boolean(olMatch);
      const list = document.createElement(ordered ? "ol" : "ul");
      let firstText = "";
      while (idx < lines.length) {
        const m = ordered
          ? /^\s*\d{1,9}[.)]\s+(.*)$/.exec(lines[idx])
          : /^\s*[-*+]\s+(.*)$/.exec(lines[idx]);
        if (!m) break;
        if (!firstText) firstText = m[1];
        const li = document.createElement("li");
        appendInline(li, m[1], opts);
        list.appendChild(li);
        idx++;
      }
      pushSection(list, firstText || "list");
      continue;
    }

    // Paragraph (stop at blank line or next block opener)
    const pLines: string[] = [];
    while (idx < lines.length) {
      const cur = lines[idx];
      const curTrim = cur.trim();
      if (!curTrim) break;
      if (
        pLines.length > 0 &&
        (/^(#{1,6})\s+/.test(curTrim) ||
          /^(`{3,}|~{3,})/.test(curTrim) ||
          /^\s*>/.test(cur) ||
          /^\s*[-*+]\s+/.test(cur) ||
          /^\s*\d{1,9}[.)]\s+/.test(cur) ||
          /^(?:-{3,}|\*{3,}|_{3,})$/.test(curTrim) ||
          /^<svg\b/i.test(curTrim))
      ) {
        break;
      }
      pLines.push(cur);
      idx++;
    }
    const p = document.createElement("p");
    appendInline(p, pLines.join(" "), opts);
    pushSection(p, pLines.join(" "));
  }

  return sections;
}
