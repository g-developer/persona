import { useCallback, useEffect, useId, useMemo, useState } from "react";
import { t } from "../i18n";
import { Button, Dialog, Switch } from "../ui/atoms";
import { ShareSize } from "../ui/share-tokens";
import "../ui/share-tokens.css";
import { defaultReviewTitle, resolveLocalReviewAssets, type ResolvedReviewAsset } from "./review-assets";
import {
  createReviewShare,
  getReviewShare,
  listReviewShares,
  revokeReviewShare,
  updateReviewShare,
  type ReviewAssetInfo,
  type ReviewExternalComment,
  type ReviewSnapshotDetail,
  type ReviewSnapshotSummary,
} from "./review-client";

export interface ReviewDraftInput {
  markdown: string;
  mid?: string;
  sid?: string;
  cwd?: string;
  itemId?: string;
  defaultTitle?: string;
}

const label = (key: string, params?: Record<string, string | number>) => t(`review-sharing.${key}`, params);

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

function formatTime(iso: string | null): string {
  if (!iso) return label("expiry_never");
  const d = new Date(iso);
  return Number.isFinite(d.getTime()) ? d.toLocaleString() : iso;
}

function absoluteURL(raw: string): string {
  if (/^https?:\/\//i.test(raw)) return raw;
  if (typeof window !== "undefined" && raw.startsWith("/")) return `${window.location.origin}${raw}`;
  return raw;
}

type Stage = "publish" | "created" | "list" | "detail";

export default function ReviewShareDialog({
  draft,
  onClose,
}: {
  draft?: ReviewDraftInput;
  onClose: () => void;
}) {
  const [stage, setStage] = useState<Stage>(draft ? "publish" : "list");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  // Publish state
  const [title, setTitle] = useState(() => (draft ? defaultReviewTitle(draft.markdown, draft.defaultTitle) : ""));
  const [passcode, setPasscode] = useState("");
  const [expiryHours, setExpiryHours] = useState<number>(168);
  const [assets, setAssets] = useState<ResolvedReviewAsset[]>([]);
  const [assetsLoading, setAssetsLoading] = useState(false);
  const [confirmed, setConfirmed] = useState(false);
  const [createdURL, setCreatedURL] = useState("");
  const [copied, setCopied] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);

  // Manage state
  const [reviews, setReviews] = useState<ReviewSnapshotSummary[]>([]);
  const [selected, setSelected] = useState<{
    review: ReviewSnapshotDetail;
    assets: ReviewAssetInfo[];
    comments: ReviewExternalComment[];
  } | null>(null);
  const [confirmRevoke, setConfirmRevoke] = useState(false);

  const titleID = useId();
  const passID = useId();
  const expiryID = useId();
  const ackID = useId();

  useEffect(() => {
    if (!draft) return;
    const ac = new AbortController();
    setAssetsLoading(true);
    void resolveLocalReviewAssets(draft.markdown, draft.mid, draft.cwd, ac.signal)
      .then((res) => {
        if (!ac.signal.aborted) setAssets(res);
      })
      .finally(() => {
        if (!ac.signal.aborted) setAssetsLoading(false);
      });
    return () => ac.abort();
  }, [draft]);

  const loadList = useCallback(async () => {
    setBusy(true);
    setError("");
    try {
      const res = await listReviewShares(
        draft?.mid && draft?.sid ? { source_machine: draft.mid, source_session: draft.sid } : undefined,
      );
      setReviews(res.reviews ?? []);
    } catch {
      setError(label("error"));
    } finally {
      setBusy(false);
    }
  }, [draft?.mid, draft?.sid]);

  useEffect(() => {
    if (stage === "list") {
      void loadList();
    }
  }, [stage, loadList]);

  const openDetail = async (id: string) => {
    setBusy(true);
    setError("");
    try {
      const res = await getReviewShare(id);
      setSelected(res);
      setStage("detail");
    } catch {
      setError(label("error"));
    } finally {
      setBusy(false);
    }
  };

  const readyAssets = useMemo(() => assets.filter((a) => a.status === "ready"), [assets]);
  const canPublish = Boolean(
    draft && !busy && !assetsLoading && confirmed && title.trim().length > 0 && (passcode === "" || passcode.length >= 4),
  );

  const handlePublish = async () => {
    if (!draft || !canPublish) return;
    setBusy(true);
    setError("");
    setCopied(false);
    setCopyFailed(false);
    try {
      const res = await createReviewShare({
        title: title.trim(),
        markdown: draft.markdown,
        source_machine: draft.mid,
        source_session: draft.sid,
        source_item_id: draft.itemId,
        passcode: passcode || undefined,
        expires_in_hours: expiryHours || undefined,
        confirmed: true,
        assets: readyAssets.map((a) => ({
          original_ref: a.originalRef,
          filename: a.filename,
          mime_type: a.mimeType,
          data_base64: a.dataBase64,
        })),
      });
      setCreatedURL(absoluteURL(res.public_url));
      setStage("created");
    } catch {
      setError(label("error"));
    } finally {
      setBusy(false);
    }
  };

  const handleCopy = async () => {
    if (!createdURL) return;
    try {
      await navigator.clipboard.writeText(createdURL);
      setCopied(true);
      setCopyFailed(false);
    } catch {
      setCopyFailed(true);
    }
  };

  const handleToggleLock = async (rev: ReviewSnapshotDetail, nextLocked: boolean) => {
    setBusy(true);
    setError("");
    try {
      const res = await updateReviewShare(rev.id, { locked: nextLocked });
      setSelected((cur) => (cur ? { ...cur, review: { ...cur.review, ...res.review } } : cur));
    } catch {
      setError(label("error"));
    } finally {
      setBusy(false);
    }
  };

  const handleRevoke = async (id: string) => {
    setBusy(true);
    setError("");
    setConfirmRevoke(false);
    try {
      const res = await revokeReviewShare(id);
      setSelected((cur) => (cur ? { ...cur, review: { ...cur.review, ...res.review } } : cur));
    } catch {
      setError(label("error"));
    } finally {
      setBusy(false);
    }
  };

  const statusText = (s: ReviewSnapshotSummary["status"]) => label(`status_${s}`);

  return (
    <>
      <Dialog
        open
        onClose={() => { if (!busy) onClose(); }}
        title={label("title")}
        width={ShareSize.sheet}
        footer={
          <div className="share-buttons">
            {stage === "detail" && (
              <Button onClick={() => { setSelected(null); setStage("list"); }} disabled={busy}>
                {label("back")}
              </Button>
            )}
            {stage === "publish" && (
              <Button tone="primary" onClick={() => void handlePublish()} disabled={!canPublish}>
                {label("publish")}
              </Button>
            )}
            <Button onClick={onClose} disabled={busy}>
              {label("done")}
            </Button>
          </div>
        }
      >
        <div className="share-stack">
          {draft && stage !== "detail" && stage !== "created" && (
            <div className="share-buttons">
              <Button tone={stage === "publish" ? "primary" : "quiet"} onClick={() => setStage("publish")} disabled={busy}>
                {label("publish_tab")}
              </Button>
              <Button tone={stage === "list" ? "primary" : "quiet"} onClick={() => setStage("list")} disabled={busy}>
                {label("manage_tab")}
              </Button>
            </div>
          )}

          {error && (
            <div role="alert" className="share-error share-text">
              {error}{" "}
              {stage === "list" && (
                <Button onClick={() => void loadList()} disabled={busy}>
                  {label("refresh")}
                </Button>
              )}
            </div>
          )}

          {stage === "publish" && draft && (
            <div className="share-stack">
              <label className="share-stack" htmlFor={titleID}>
                <strong>{label("doc_title")}</strong>
                <input
                  id={titleID}
                  className="share-field"
                  value={title}
                  maxLength={200}
                  disabled={busy}
                  placeholder={label("doc_title_placeholder")}
                  onChange={(e) => setTitle(e.target.value)}
                />
              </label>

              <div className="share-row">
                <label className="share-stack flex-1" htmlFor={passID}>
                  <strong>{label("passcode_label")}</strong>
                  <input
                    id={passID}
                    type="password"
                    className="share-field"
                    value={passcode}
                    maxLength={128}
                    disabled={busy}
                    placeholder={label("passcode_placeholder")}
                    onChange={(e) => setPasscode(e.target.value)}
                  />
                </label>

                <label className="share-stack flex-1" htmlFor={expiryID}>
                  <strong>{label("expiry_label")}</strong>
                  <select
                    id={expiryID}
                    className="share-field"
                    value={expiryHours}
                    disabled={busy}
                    onChange={(e) => setExpiryHours(Number(e.target.value))}
                  >
                    <option value={0}>{label("expiry_never")}</option>
                    <option value={24}>{label("expiry_24h")}</option>
                    <option value={72}>{label("expiry_3d")}</option>
                    <option value={168}>{label("expiry_7d")}</option>
                    <option value={720}>{label("expiry_30d")}</option>
                  </select>
                </label>
              </div>

              <section className="share-stack share-box">
                <h3>{label("assets_heading", { count: assets.length })}</h3>
                {assetsLoading && <p className="share-label">{label("assets_loading")}</p>}
                {!assetsLoading && assets.length === 0 && <p className="share-label">{label("assets_empty")}</p>}
                {assets.map((a) => (
                  <div key={a.originalRef} className="share-row">
                    <span className="min-w-0 flex-1 truncate font-mono text-xs">{a.originalRef}</span>
                    <span className={a.status === "ready" ? "share-label" : "share-error share-label"}>
                      {a.status === "ready"
                        ? label("asset_ready", { size: formatSize(a.sizeBytes) })
                        : label(`asset_${a.status}`)}
                    </span>
                  </div>
                ))}
              </section>

              <section className="share-stack share-box">
                <h3>{label("markdown_preview")}</h3>
                <pre className="max-h-40 overflow-y-auto whitespace-pre-wrap text-xs text-ink-2">
                  {draft.markdown.slice(0, 1500)}
                </pre>
              </section>

              <label htmlFor={ackID} className="share-selection">
                <input
                  id={ackID}
                  type="checkbox"
                  checked={confirmed}
                  disabled={busy || assetsLoading}
                  onChange={(e) => setConfirmed(e.target.checked)}
                />
                <span>{label("confirm_ack")}</span>
              </label>
            </div>
          )}

          {stage === "created" && (
            <div className="share-stack share-box">
              <h3>{label("created_title")}</h3>
              <p className="share-label">{label("created_once")}</p>
              <div className="share-link" data-review-share-link>
                {createdURL}
              </div>
              <div className="share-buttons">
                <Button tone="primary" onClick={() => void handleCopy()}>
                  {label("copy")}
                </Button>
                <Button onClick={() => window.open(createdURL, "_blank", "noopener,noreferrer")}>
                  {label("open_link")}
                </Button>
                <Button onClick={() => setStage("list")}>{label("manage_tab")}</Button>
              </div>
              {(copied || copyFailed) && (
                <p role="status" className="share-label">
                  {label(copyFailed ? "copy_failed" : "copied")}
                </p>
              )}
            </div>
          )}

          {stage === "list" && (
            <section className="share-stack">
              {reviews.length === 0 && !busy && <p className="share-label">{label("empty_list")}</p>}
              {reviews.map((rev) => (
                <div key={rev.id} className="share-box share-row">
                  <div className="min-w-0 flex-1">
                    <div className="share-row">
                      <strong className="truncate">{rev.title}</strong>
                      <span className="share-label">{statusText(rev.status)}</span>
                    </div>
                    <div className="share-label">
                      {label("meta_summary", { comments: rev.comment_count, assets: rev.asset_count })} ·{" "}
                      {formatTime(rev.expires_at)}
                      {rev.has_passcode ? ` · ${label("passcode_on")}` : ""}
                    </div>
                  </div>
                  <Button onClick={() => void openDetail(rev.id)} disabled={busy}>
                    {label("view")}
                  </Button>
                </div>
              ))}
            </section>
          )}

          {stage === "detail" && selected && (
            <div className="share-stack">
              <div className="share-box share-stack">
                <div className="share-row">
                  <strong className="min-w-0 flex-1 truncate">{selected.review.title}</strong>
                  <span className="share-label">{statusText(selected.review.status)}</span>
                </div>
                <div className="share-label">
                  {label("meta_summary", {
                    comments: selected.comments.length,
                    assets: selected.assets.length,
                  })}{" "}
                  · {formatTime(selected.review.expires_at)}
                </div>
                {selected.review.status !== "revoked" && selected.review.status !== "expired" && (
                  <>
                    <div className="share-toggle">
                      <div>
                        <strong>{label("lock_toggle")}</strong>
                        <p className="share-label">{label("lock_help")}</p>
                      </div>
                      <Switch
                        label={label("lock_toggle")}
                        on={selected.review.locked}
                        disabled={busy}
                        onChange={(next) => void handleToggleLock(selected.review, next)}
                      />
                    </div>
                    <div className="share-buttons">
                      <Button tone="danger" onClick={() => setConfirmRevoke(true)} disabled={busy}>
                        {label("revoke")}
                      </Button>
                    </div>
                  </>
                )}
              </div>

              <section className="share-stack share-box">
                <h3>{label("comments_heading", { count: selected.comments.length })}</h3>
                <p role="note" className="share-warning share-label">
                  {label("untrusted_warning")}
                </p>
                {selected.comments.length === 0 ? (
                  <p className="share-label">{label("comments_empty")}</p>
                ) : (
                  selected.comments.map((c) => (
                    <div key={c.id} className="share-box share-stack">
                      <div className="share-row">
                        <strong>{c.author_name}</strong>
                        <span className="share-label">{c.section_key}</span>
                        <span className="share-label">{formatTime(c.created_at)}</span>
                      </div>
                      <div className="share-text">{c.body}</div>
                    </div>
                  ))
                )}
              </section>
            </div>
          )}
        </div>
      </Dialog>

      {confirmRevoke && selected && (
        <Dialog
          open
          title={label("confirm_revoke")}
          onClose={() => setConfirmRevoke(false)}
          footer={
            <div className="share-buttons">
              <Button onClick={() => setConfirmRevoke(false)} disabled={busy}>
                {label("cancel")}
              </Button>
              <Button tone="danger" onClick={() => void handleRevoke(selected.review.id)} disabled={busy}>
                {label("revoke")}
              </Button>
            </div>
          }
        >
          <p>{label("revoke_help")}</p>
        </Dialog>
      )}
    </>
  );
}
