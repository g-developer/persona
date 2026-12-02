import { useMemo, useState } from "react";
import { t } from "../../i18n";
import { conversationPage, spacePage } from "../../lib/conversation-page";
import { machineWithHub } from "../../lib/mesh";
import { href, navigate, onLinkClick, type Route } from "../../lib/router";
import { resolveSessionRelations, sessionRelationParent, type RelatedSession, type SessionRelationLink } from "../../lib/session-relations";
import { useStore } from "../../lib/store";
import type { AssistantInfo, Session } from "../../lib/types";
import { useChildSessions } from "../../lib/use-child-sessions";
import { cx, Menu, useMenu, type MenuItem } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

function relationRoute(row: SessionRelationLink): Route {
  if (row.assistant && row.space) return spacePage(row.space, row.sid);
  if (row.assistant) return conversationPage(row.sid, row.mid, row.manager, undefined, true);
  return { name: "session", sid: row.sid, mid: row.mid };
}

function StepLink({ row, previous }: { row?: RelatedSession; previous?: boolean }) {
  const label = t(previous ? "session-relations.previous" : "session-relations.next");
  const icon = <Icon name={previous ? "chevronLeft" : "chevronRight"} size={14} />;
  const style = "flex h-7 w-7 shrink-0 items-center justify-center rounded-control";
  if (!row) return <button type="button" disabled aria-label={label} className={cx(style, "text-ink-3 opacity-50")}>{icon}</button>;
  const to = relationRoute(row);
  return <a href={href(to)} onClick={(e) => onLinkClick(e, to)} aria-label={label} title={row.label}
    className={cx(style, "text-ink-2 hover:bg-hover hover:text-ink")}>{icon}</a>;
}

export interface SessionRelationBarProps {
  session: Session;
  assistant: AssistantInfo | null;
}

export function SessionRelationBar({ session, assistant }: SessionRelationBarProps) {
  const cached = useStore((s) => Object.values(s.sessions).flat());
  const summaries = useStore((s) => s.sessionSummaries);
  const todos = useStore((s) => s.todos);
  const machines = useStore((s) => s.machines);
  const parent = sessionRelationParent(session);
  const readSiblings = Boolean(parent && !session.todo);
  const { rows: children } = useChildSessions(parent?.mid ?? "", parent?.sid ?? "", readSiblings, readSiblings);
  const machineNames = useMemo(() => new Map(machines.map((m) => [m.id, machineWithHub(m.id, machines)])), [machines]);
  const relations = useMemo(() => resolveSessionRelations({
    session,
    sessions: [...cached, ...summaries, ...children],
    conversations: assistant?.conversations ?? [],
    todos,
    main: assistant?.main ? { sid: assistant.main, mid: assistant.main_machine_id || assistant.machine_id, manager: assistant.manager } : undefined,
    background: assistant?.background_supervisor,
    machineNames,
  }), [session, cached, summaries, children, assistant, todos, machineNames]);
  const { root, parent: direct, todo, currentKey, siblingsTotal, recentAndActive, older, prevSibling, nextSibling } = relations;
  const menu = useMenu();
  const [olderOpen, setOlderOpen] = useState(false);
  const crumbs: { label: string; to: Route; main?: boolean }[] = [];
  if (root) crumbs.push({ label: root.label, to: relationRoute(root), main: true });
  if (direct) crumbs.push({ label: direct.label, to: relationRoute(direct) });
  if (todo) crumbs.push({ label: todo.title || t("session-relations.todo"), to: { name: "todos", id: todo.id, manager: todo.manager } });
  if (!crumbs.length && siblingsTotal <= 1) return null;

  const siblingItem = (row: RelatedSession): MenuItem => {
    const current = row.key === currentKey;
    const machine = row.machineName || t("session-relations.unknown_machine");
    return {
      key: row.key,
      label: row.label,
      state: row.state,
      checked: current,
      radio: true,
      current,
      lead: <span title={machine} className={cx("max-w-20 shrink-0 truncate rounded px-1 text-submeta", current ? "bg-ai-tint font-semibold text-ai" : "bg-field text-ink-2")}>{machine}</span>,
      onSelect: () => { if (!current) navigate(relationRoute(row)); },
    };
  };
  const items: MenuItem[] = menu.anchor ? recentAndActive.map(siblingItem) : [];
  if (menu.anchor && older.length) {
    items.push({
      key: "older",
      label: t("session-relations.older", { count: older.length }),
      icon: olderOpen ? "chevron" : "chevronRight",
      expanded: olderOpen,
      divider: true,
      keepOpen: true,
      onSelect: () => setOlderOpen((open) => !open),
    });
    if (olderOpen) items.push(...older.map(siblingItem));
  }
  return (
    <nav aria-label={t("session-relations.navigation")} className="flex h-8 min-h-8 shrink-0 items-center justify-between gap-1 border-b border-line bg-page px-2 text-submeta">
      <ol className="flex min-w-0 flex-1 items-center gap-0.5">
        {crumbs.map(({ label, to, main }, i) => (
          <li key={href(to)} className="flex min-w-0 items-center gap-0.5">
            {i > 0 && <Icon name="chevronRight" size={11} className="shrink-0 text-ink-3" />}
            <a href={href(to)} onClick={(e) => onLinkClick(e, to)} title={label}
              className="flex h-7 min-w-0 items-center gap-1 rounded-control bg-field px-1.5 text-ink-2 hover:bg-hover hover:text-ink">
              {main && <Icon name="arrowLeft" size={12} className="shrink-0" />}
              <span className="min-w-0 truncate">{label}</span>
            </a>
          </li>
        ))}
      </ol>
      {siblingsTotal > 1 && <div className="flex shrink-0 items-center gap-0.5">
        <StepLink row={prevSibling} previous />
        <button type="button" aria-haspopup="menu" aria-expanded={Boolean(menu.anchor)} onClick={(e) => { setOlderOpen(false); menu.open(e); }}
          className="flex h-7 items-center gap-1 whitespace-nowrap rounded-full bg-field px-2 font-medium text-ink-2 hover:bg-hover hover:text-ink">
          {t("session-relations.batch", { count: recentAndActive.length })}
          <Icon name="chevron" size={11} />
        </button>
        <StepLink row={nextSibling} />
      </div>}
      {menu.anchor && siblingsTotal > 1 && <Menu anchor={menu.anchor} items={items} onClose={menu.close} align="right" width={340} />}
    </nav>
  );
}
