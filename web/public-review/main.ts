import "virtual:public-review-palette";
import "../src/ui/share-tokens.css";
import "./style.css";
import en from "../src/i18n/locales/en/public-review.json";
import zh from "../src/i18n/locales/zh-Hans/public-review.json";
import ja from "../src/i18n/locales/ja/public-review.json";
import { renderReviewMarkdown, type RenderedSection } from "./markdown";
import { ReviewViewerController, threadsForSection, type ReviewViewerState } from "./viewer";

const primary = navigator.language.split("-")[0];
const lang = primary === "zh" ? "zh-Hans" : primary === "ja" ? "ja" : "en";
const strings = lang === "zh-Hans" ? zh : lang === "ja" ? ja : en;
type Key = `public-review.${keyof typeof en}`;
const t = (key: Key, vars?: Record<string, string | number>) => {
  let out = strings[key.slice("public-review.".length) as keyof typeof en];
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      out = out.replace(`{${k}}`, String(v));
    }
  }
  return out;
};

document.documentElement.lang = lang;
const scheme = matchMedia("(prefers-color-scheme: dark)");
const applyScheme = () => document.documentElement.classList.toggle("dark", scheme.matches);
applyScheme();
scheme.addEventListener("change", applyScheme);

function el<K extends keyof HTMLElementTagNameMap>(tag: K, className?: string, text?: string): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

const root = document.querySelector<HTMLElement>("#viewer")!;
const match = /^\/r\/([A-Za-z0-9_-]{22,128})$/.exec(location.pathname);
const token = match?.[1] ?? "";

let cachedReviewId = "";
let cachedSections: RenderedSection[] = [];
let draftCommentBody = "";
let draftReplyBody = "";

const controller = new ReviewViewerController(token, render);

function formatDate(iso: string): string {
  const d = new Date(iso);
  if (!Number.isFinite(d.getTime())) return iso;
  return new Intl.DateTimeFormat(lang, { dateStyle: "medium", timeStyle: "short" }).format(d);
}

function render(state: ReviewViewerState) {
  const masthead = el("header", "review-masthead");
  masthead.append(el("div", "review-eyebrow", t("public-review.eyebrow")));

  if (state.phase === "ready" && state.review) {
    const rev = state.review;
    document.title = `${rev.title} · Persona`;
    masthead.append(el("h1", "review-title", rev.title), el("p", "review-intro", t("public-review.intro")));

    const metaRow = el("div", "review-meta-row");
    const meta = el("div", "review-meta");
    meta.append(el("span", "review-badge", t("public-review.frozen")));
    if (rev.locked) {
      meta.append(el("span", "review-badge review-badge-locked", t("public-review.locked_badge")));
    }
    meta.append(
      el("span", undefined, rev.expires_at ? t("public-review.expires", { date: formatDate(rev.expires_at) }) : t("public-review.no_expiry")),
    );

    const reviewerBar = el("div", "review-reviewer-bar");
    reviewerBar.append(
      el("span", undefined, state.viewer.has_name ? t("public-review.reviewer_label", { name: state.viewer.display_name }) : t("public-review.reviewer_unset")),
    );
    const editBtn = el("button", "review-btn review-btn-quiet", t(state.viewer.has_name ? "public-review.edit_name" : "public-review.reviewer_unset"));
    editBtn.type = "button";
    editBtn.addEventListener("click", () => controller.openNicknameModal());
    reviewerBar.append(editBtn);

    metaRow.append(meta, reviewerBar);
    masthead.append(metaRow);

    if (cachedReviewId !== rev.id) {
      cachedReviewId = rev.id;
      cachedSections = renderReviewMarkdown(rev.markdown, {
        token,
        assets: rev.assets ?? [],
        blockedImageText: (alt) => t("public-review.external_image_blocked", { alt: alt || t("public-review.external_image_unnamed") }),
      });
    }

    const layout = el("div", "review-layout");
    const docCol = el("article", "review-doc");
    if (rev.locked) {
      docCol.append(el("div", "review-locked-banner", t("public-review.locked_banner")));
    }

    const counts = new Map<string, number>();
    for (const c of state.comments) {
      counts.set(c.section_key, (counts.get(c.section_key) ?? 0) + 1);
    }

    for (const sec of cachedSections) {
      const count = counts.get(sec.sectionKey) ?? 0;
      const isActive = state.activeSection === sec.sectionKey;
      const row = el("div", `review-block${isActive ? " review-block-active" : ""}`);
      row.dataset.sectionKey = sec.sectionKey;

      const bodyWrap = el("div", "review-block-body");
      bodyWrap.append(sec.element);

      const anchorBtn = el("button", `review-anchor-btn${count > 0 ? " review-anchor-btn-has" : ""}`);
      anchorBtn.type = "button";
      anchorBtn.textContent = count > 0 ? String(count) : t("public-review.comment_anchor");
      anchorBtn.setAttribute("aria-label", `${t("public-review.comments_heading")}: ${sec.label}`);
      anchorBtn.addEventListener("click", () => controller.selectSection(sec.sectionKey));

      row.append(bodyWrap, anchorBtn);
      docCol.append(row);
    }

    const drawer = renderDrawer(state);
    layout.append(docCol, drawer);
    const nodes: HTMLElement[] = [masthead, layout, el("footer", "review-footer", t("public-review.footer_note"))];
    if (state.nicknamePrompt.open) nodes.push(renderNicknameModal(state));
    root.replaceChildren(...nodes);
    return;
  }

  document.title = `${t("public-review.title")} · Persona`;
  masthead.append(el("h1", "review-title", t("public-review.title")));

  const box = el("section", "review-state review-drawer");
  if (state.phase === "passcode") {
    box.append(el("h2", "review-drawer-title", t("public-review.passcode_title")));
    box.append(el("p", "review-hint", t("public-review.passcode_help")));
    const form = el("form", "review-form");
    const input = el("input", "review-input");
    input.type = "password";
    input.placeholder = t("public-review.passcode_placeholder");
    input.autocomplete = "off";
    const submit = el("button", "review-btn review-btn-primary", t("public-review.unlock"));
    submit.type = "submit";
    submit.disabled = state.busy;
    form.addEventListener("submit", (e) => {
      e.preventDefault();
      void controller.unlock(input.value);
    });
    if (state.errorCode === "invalid_passcode" || state.errorCode === "rate_limited") {
      form.append(el("p", "review-error", t(`public-review.${state.errorCode}`)));
    }
    form.append(input, submit);
    box.append(form);
  } else {
    box.setAttribute("role", "status");
    const phaseKey = state.phase === "expired" || state.phase === "revoked" || state.phase === "error" || state.phase === "loading"
      ? state.phase
      : "unavailable";
    box.append(el("h2", "review-drawer-title", t(`public-review.${phaseKey}`)));
    if (phaseKey !== "loading") {
      box.append(el("p", "review-hint", t(`public-review.${phaseKey}_help`)));
    }
    if (phaseKey === "error") {
      const retry = el("button", "review-btn", t("public-review.retry"));
      retry.type = "button";
      retry.disabled = state.busy;
      retry.addEventListener("click", () => void controller.load());
      box.append(retry);
    }
  }

  root.replaceChildren(masthead, box, el("footer", "review-footer", t("public-review.footer_note")));
}

function renderDrawer(state: ReviewViewerState): HTMLElement {
  const aside = el("aside", "review-drawer");
  const head = el("div", "review-drawer-head");
  const activeKey = state.activeSection;
  const activeSec = cachedSections.find((s) => s.sectionKey === activeKey);
  head.append(el("h2", "review-drawer-title", t("public-review.comments_heading")));
  if (activeKey) {
    const close = el("button", "review-btn review-btn-quiet", t("public-review.close_panel"));
    close.type = "button";
    close.addEventListener("click", () => controller.selectSection(null));
    head.append(close);
  }
  aside.append(head);

  if (!activeKey || !activeSec) {
    aside.append(el("p", "review-hint", t("public-review.select_section_hint")));
    aside.append(el("p", "review-hint", t("public-review.comments_count", { count: state.comments.length })));
    return aside;
  }

  aside.append(el("p", "review-hint", activeSec.label));

  const threads = threadsForSection(state.comments, activeKey);
  const list = el("div", "review-thread-list");
  if (!threads.length) {
    list.append(el("p", "review-hint", t("public-review.no_comments_section")));
  }
  for (const thread of threads) {
    list.append(renderCommentCard(thread.comment, false, state));
    for (const reply of thread.replies) {
      list.append(renderCommentCard(reply, true, state));
    }
    if (state.replyToId === thread.comment.id && !state.review?.locked) {
      list.append(renderCommentForm(activeKey, thread.comment.id, thread.comment.author_name, state.busy));
    }
  }
  aside.append(list);

  if (!state.review?.locked) {
    aside.append(renderCommentForm(activeKey, null, null, state.busy));
  }
  return aside;
}

function renderCommentCard(c: ReviewViewerState["comments"][number], isReply: boolean, state: ReviewViewerState): HTMLElement {
  const card = el("div", `review-comment${isReply ? " review-comment-reply" : ""}`);
  const head = el("div", "review-comment-head");
  const authorWrap = el("span");
  authorWrap.append(el("span", "review-comment-author", c.author_name));
  if (c.is_mine) {
    authorWrap.append(el("span", "review-comment-mine", `(${t("public-review.mine")})`));
  }
  head.append(authorWrap, el("span", "review-comment-time", formatDate(c.created_at)));
  card.append(head, el("div", "review-comment-body", c.body));
  if (!isReply && !state.review?.locked) {
    const actions = el("div", "review-comment-actions");
    const replyBtn = el("button", "review-btn review-btn-quiet", t("public-review.reply"));
    replyBtn.type = "button";
    replyBtn.addEventListener("click", () => controller.setReplyTo(state.replyToId === c.id ? null : c.id));
    actions.append(replyBtn);
    card.append(actions);
  }
  return card;
}

function renderCommentForm(sectionKey: string, parentId: string | null, replyAuthor: string | null, busy: boolean): HTMLElement {
  const form = el("form", "review-form");
  if (replyAuthor) {
    form.append(el("div", "review-hint", t("public-review.replying_to", { name: replyAuthor })));
  }
  const textarea = el("textarea", "review-textarea");
  textarea.placeholder = t(parentId ? "public-review.reply_placeholder" : "public-review.comment_placeholder");
  textarea.maxLength = 4000;
  textarea.value = parentId ? draftReplyBody : draftCommentBody;
  textarea.addEventListener("input", () => {
    if (parentId) draftReplyBody = textarea.value;
    else draftCommentBody = textarea.value;
  });
  const row = el("div", "review-meta");
  const btn = el("button", "review-btn review-btn-primary", t(parentId ? "public-review.submit" : "public-review.add_comment"));
  btn.type = "submit";
  btn.disabled = busy;
  row.append(btn);
  if (parentId) {
    const cancel = el("button", "review-btn review-btn-quiet", t("public-review.cancel"));
    cancel.type = "button";
    cancel.addEventListener("click", () => {
      draftReplyBody = "";
      controller.setReplyTo(null);
    });
    row.append(cancel);
  }
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    void controller.submitComment(sectionKey, textarea.value, parentId).then((ok) => {
      if (ok) {
        textarea.value = "";
        if (parentId) draftReplyBody = "";
        else draftCommentBody = "";
      }
    });
  });
  form.append(textarea, row);
  return form;
}

function renderNicknameModal(state: ReviewViewerState): HTMLElement {
  const backdrop = el("div", "review-modal-backdrop");
  const modal = el("div", "review-modal");
  modal.setAttribute("role", "dialog");
  modal.setAttribute("aria-modal", "true");
  modal.append(el("h2", undefined, t("public-review.nickname_title")), el("p", "review-hint", t("public-review.nickname_help")));
  const form = el("form", "review-form");
  const input = el("input", "review-input");
  input.type = "text";
  input.maxLength = 40;
  input.value = state.viewer.display_name;
  input.placeholder = t("public-review.nickname_placeholder");
  const row = el("div", "review-meta");
  const save = el("button", "review-btn review-btn-primary", t("public-review.save_name"));
  save.type = "submit";
  save.disabled = state.busy;
  const cancel = el("button", "review-btn", t("public-review.cancel"));
  cancel.type = "button";
  cancel.addEventListener("click", () => controller.closeNicknameModal());
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    void controller.saveNickname(input.value);
  });
  row.append(save, cancel);
  form.append(input, row);
  modal.append(form);
  backdrop.append(modal);
  queueMicrotask(() => input.focus());
  return backdrop;
}

if (token) {
  render(controller.state);
  void controller.load();
} else {
  render({ ...controller.state, phase: "unavailable" });
}
