import { BASE } from "./base";
import { dirName, resolveRef } from "./files";
import { decodeURIComponentSafe } from "./uri";

const HTML_EXT_RE = /\.html?$/i;
const EXTERNAL_URL_RE = /^https?:\/\//i;
const BLOCKED_SCHEME_RE = /^(?:javascript|vbscript|data|file):/i;

/** Reports whether path names a static HTML document. */
export function isHtmlFilePath(path: string): boolean {
  const clean = path.trim().split(/[?#]/)[0];
  return HTML_EXT_RE.test(clean);
}

/** Builds the dedicated app route path for viewing a machine HTML file in a sandboxed browser tab. */
export function htmlFileViewPath(mid: string, path: string): string {
  return `/machines/${encodeURIComponent(mid)}/html?path=${encodeURIComponent(path)}`;
}

/** Joins and normalizes a POSIX relative href (preserving #hash) against the directory of baseFilePath. */
export function resolveRelativeMachinePath(
  baseFilePath: string,
  href: string,
): { path: string; hash: string } | null {
  const trimmed = href.trim();
  if (!trimmed || trimmed.startsWith("#") || trimmed.startsWith("//") || /^[A-Za-z][A-Za-z0-9+.-]*:/.test(trimmed)) {
    return null;
  }
  const hashIdx = trimmed.indexOf("#");
  const hash = hashIdx >= 0 ? trimmed.slice(hashIdx) : "";
  const rawRel = (hashIdx >= 0 ? trimmed.slice(0, hashIdx) : trimmed).split("?")[0];
  if (!rawRel) return null;

  const decoded = decodeURIComponentSafe(rawRel);
  const baseDir = dirName(baseFilePath) || "/";
  const parts = (decoded.startsWith("/") ? decoded : `${baseDir.replace(/\/+$/, "")}/${decoded}`).split("/");
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === ".") continue;
    if (part === "..") {
      stack.pop();
      continue;
    }
    stack.push(part);
  }
  return { path: `/${stack.join("/")}`, hash };
}

/** Strips unsafe redirects/schemes and rewrites relative links inside a fetched HTML page so multi-page reports navigate inside the sandboxed viewer. */
export function rewriteHtmlForSandboxedTab(
  rawHtml: string,
  mid: string,
  filePath: string,
  downloadUrlOf: (targetPath: string) => string,
): { html: string; title: string } {
  const doc = new DOMParser().parseFromString(rawHtml, "text/html");
  for (const node of doc.querySelectorAll('base, meta[http-equiv="refresh" i]')) {
    node.remove();
  }
  const anchors = doc.querySelectorAll("a[href]");
  for (const a of anchors) {
    const rawHref = a.getAttribute("href")?.trim() ?? "";
    if (!rawHref || rawHref.startsWith("#")) continue;
    if (BLOCKED_SCHEME_RE.test(rawHref)) {
      a.setAttribute("href", "#");
      a.removeAttribute("target");
      continue;
    }
    if (EXTERNAL_URL_RE.test(rawHref)) {
      a.setAttribute("target", "_blank");
      a.setAttribute("rel", "noopener noreferrer");
      continue;
    }
    const resolved = resolveRelativeMachinePath(filePath, rawHref);
    if (!resolved) continue;
    if (isHtmlFilePath(resolved.path)) {
      a.setAttribute("href", `${BASE}${htmlFileViewPath(mid, resolved.path)}${resolved.hash}`);
      a.setAttribute("target", "_top");
      a.setAttribute("rel", "noopener noreferrer");
    } else {
      a.setAttribute("href", `${downloadUrlOf(resolved.path)}${resolved.hash}`);
      a.setAttribute("target", "_blank");
      a.setAttribute("rel", "noopener noreferrer");
    }
  }
  const title = doc.title?.trim() ?? "";
  return {
    html: `<!DOCTYPE html>\n${doc.documentElement.outerHTML}`,
    title,
  };
}

/** Resolves a ref relative to cwd for path-link URL construction. */
export function resolveMachineLinkPath(cwd: string | undefined, path: string): string {
  return resolveRef(cwd ?? "", path) || path;
}
