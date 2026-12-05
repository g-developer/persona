// Dedicated lazy-loaded tab viewer for HTML files on a connected machine.
// Renders inside a sandboxed <iframe srcDoc> WITHOUT allow-same-origin so machine HTML stays isolated from Persona credentials.
import { useCallback, useEffect, useState } from "react";
import { t } from "../../i18n";
import { apiBlob, enc, errorText, fileDownloadURL, isAbort } from "../../lib/api";
import { dirName, fileName } from "../../lib/files";
import { rewriteHtmlForSandboxedTab } from "../../lib/html-tab-preview";
import { href, onLinkClick } from "../../lib/router";
import { useStore } from "../../lib/store";
import { Button, Loading } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export function HtmlFileView({
  mid,
  path,
  onToggleSidebar,
}: {
  mid: string;
  path: string;
  onToggleSidebar?: () => void;
}) {
  const machineName = useStore((s) => s.machines.find((m) => m.id === mid)?.name || mid);
  const [state, setState] = useState<{ status: "loading" } | { status: "ready"; html: string; title: string } | { status: "error"; message: string }>({
    status: "loading",
  });
  const [reloadTick, setReloadTick] = useState(0);

  const load = useCallback((signal?: AbortSignal) => {
    setState({ status: "loading" });
    void apiBlob(`/machines/${enc(mid)}/file/download?path=${enc(path)}`, {
      allowHtmlResponse: true,
      signal,
    })
      .then((blob) => blob.text())
      .then((rawHtml) => {
        if (signal?.aborted) return;
        const prepared = rewriteHtmlForSandboxedTab(rawHtml, mid, path, (target) =>
          fileDownloadURL(mid, target, undefined, { inline: true }),
        );
        setState({ status: "ready", html: prepared.html, title: prepared.title });
      })
      .catch((err) => {
        if (isAbort(err) || signal?.aborted) return;
        setState({ status: "error", message: errorText(err) });
      });
  }, [mid, path]);

  useEffect(() => {
    const ac = new AbortController();
    load(ac.signal);
    return () => ac.abort();
  }, [load, reloadTick]);

  useEffect(() => {
    if (state.status !== "ready" || !state.title) return;
    const prev = document.title;
    document.title = `${state.title} · ${machineName}`;
    return () => {
      document.title = prev;
    };
  }, [state, machineName]);

  const name = fileName(path) || path;
  const folder = dirName(path) || "/";
  const downloadHref = fileDownloadURL(mid, path, undefined, { inline: false });
  const filesRoute = { name: "machine" as const, mid, subview: "files" as const, path: folder };

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg" data-testid="machine-html-viewer">
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line bg-surface px-3 sm:px-4">
        {onToggleSidebar && (
          <button
            type="button"
            onClick={onToggleSidebar}
            aria-label={t("machines-files.title")}
            className="flex size-8 items-center justify-center rounded-control text-ink-2 hover:bg-hover hover:text-ink md:hidden"
          >
            <Icon name="menu" size={16} />
          </button>
        )}
        <div className="min-w-0 flex-1">
          <div className="truncate text-[13.5px] font-semibold text-ink">
            {state.status === "ready" && state.title ? state.title : name}
          </div>
          <div className="truncate font-mono text-[11px] text-ink-3" title={`${machineName}: ${path}`}>
            {machineName} · {path}
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          <a
            href={href(filesRoute)}
            onClick={(e) => onLinkClick(e, filesRoute)}
            className="inline-flex h-7 items-center gap-1 rounded-control border border-line bg-field px-2.5 text-[12px] font-medium text-ink-2 transition-colors hover:bg-hover hover:text-ink"
          >
            <Icon name="folder" size={13} />
            <span className="hidden sm:inline">{t("sidepanel.files")}</span>
          </a>
          <a
            href={downloadHref}
            download={name}
            className="inline-flex h-7 items-center gap-1 rounded-control border border-line bg-field px-2.5 text-[12px] font-medium text-ink-2 transition-colors hover:bg-hover hover:text-ink"
          >
            <Icon name="download" size={13} />
            <span className="hidden sm:inline">{t("machines-files.download")}</span>
          </a>
        </div>
      </header>

      {state.status === "loading" && (
        <div className="flex flex-1 items-center justify-center">
          <Loading label={name} />
        </div>
      )}

      {state.status === "error" && (
        <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
          <p className="max-w-lg text-[13px] text-red">
            {t("machines-files.load_error", { error: state.message })}
          </p>
          <Button tone="secondary" onClick={() => setReloadTick((n) => n + 1)}>
            {t("machines-files.retry")}
          </Button>
        </div>
      )}

      {state.status === "ready" && (
        <iframe
          title={state.title || name}
          srcDoc={state.html}
          sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox allow-top-navigation-by-user-activation"
          className="min-h-0 w-full flex-1 border-0 bg-white"
          data-testid="machine-html-iframe"
        />
      )}
    </div>
  );
}
