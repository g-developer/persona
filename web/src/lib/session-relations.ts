import { t } from "../i18n";
import { isAtsTaskSession } from "./agent-groups";
import { autoOrigin } from "./conversation-origins";
import { conversationTitle } from "./conversations";
import { sessionTitle } from "./format";
import { timeMs } from "./times";
import type { Todo } from "./todos";
import type { Session } from "./types";

interface SessionAddress {
  sid: string;
  mid: string;
}

export interface SessionRelationLink extends SessionAddress {
  label: string;
  assistant?: boolean;
  manager?: string;
  space?: string;
}

export interface RelatedSession extends SessionRelationLink {
  key: string;
  machineName?: string;
  state: "working" | "needs_you" | "done";
}

interface SessionRelationsInput {
  session: Session;
  sessions: readonly Session[];
  conversations: readonly Session[];
  todos: readonly Todo[];
  main?: SessionAddress & { manager?: string };
  background?: string;
  machineNames: ReadonlyMap<string, string>;
}

const BATCH_WINDOW_MS = 90 * 60 * 1000;
const address = (s: Session): SessionAddress => ({ mid: s.machine_id, sid: s.session_id });
const keyOf = ({ mid, sid }: SessionAddress) => `${mid}/${sid}`;
const sessionKey = (s: Session) => keyOf(address(s));
const latestTime = (s: Session) => timeMs(s.updated_at) || timeMs(s.started_at);
const roundTag = (s: Session) => /(?:^|[^A-Za-z0-9])(R\d{1,2})(?=[^0-9A-Za-z]|$)/i.exec(s.title)?.[1].toUpperCase();

function parentAddresses(s: Session): SessionAddress[] {
  const parents: SessionAddress[] = [];
  if (s.parent_session_id && s.parent_session_id !== s.session_id) {
    parents.push({ sid: s.parent_session_id, mid: s.parent_machine_id || s.machine_id });
  }
  if (s.folded_under && s.folded_under !== s.session_id) {
    parents.push({ sid: s.folded_under, mid: s.folded_under_machine_id || s.machine_id });
  }
  return parents;
}

export function sessionRelationParent(s: Session): SessionAddress | undefined {
  return parentAddresses(s)[0];
}

export function hasSessionRelations(s: Session, assistant: boolean, main?: string): boolean {
  return Boolean(s.todo || s.parent_session_id || s.folded_under || (assistant || s.assistant) && s.session_id !== main || isAtsTaskSession(s));
}

function relationState(s: Session): RelatedSession["state"] {
  if (s.state === "needs_you" || s.status === "needs_you") return "needs_you";
  if (s.state === "working" || s.status === "working" || s.starting) return "working";
  return "done";
}

function linkOf(s: Session): SessionRelationLink {
  return {
    ...address(s),
    label: s.assistant ? conversationTitle(s) : sessionTitle(s),
    assistant: s.assistant,
    manager: s.manager,
    space: s.space,
  };
}

export function resolveSessionRelations({ session, sessions, conversations, todos, main, background, machineNames }: SessionRelationsInput) {
  const byKey = new Map<string, Session>();
  for (const row of conversations) byKey.set(sessionKey(row), { ...row, assistant: true });
  for (const row of [...sessions, session]) {
    const key = sessionKey(row);
    byKey.set(key, { ...byKey.get(key), ...row });
  }
  const currentKey = sessionKey(session);
  const current = byKey.get(currentKey) ?? session;
  const root = main && main.sid !== current.session_id ? { ...main, assistant: true, label: t("sidebar.main_chat") } : undefined;
  const parents = parentAddresses(current);
  const knownParent = parents.map((p) => byKey.get(keyOf(p))).find((p) => p && !p.deleted);
  const parent = knownParent?.session_id === main?.sid ? undefined : knownParent;
  const parentRef = knownParent ? address(knownParent) : parents[0];
  const attached = current.todo;
  const fullTodo = (attached && todos.find((todo) => todo.id === attached.id))
    ?? todos.find((todo) => (todo.agents ?? []).some((agent) => agent.machine_id === current.machine_id && agent.session_id === current.session_id));
  const attachedId = attached?.id ?? fullTodo?.id;
  const todo = attachedId && { id: attachedId, title: fullTodo?.title || attached?.title || "", manager: fullTodo ? fullTodo.manager : current.manager };
  const taskConversation = current.assistant && current.session_id !== main?.sid && autoOrigin(current, background) === "task";
  const candidates = new Map<string, Session>();
  if (attachedId) {
    for (const agent of fullTodo?.agents ?? []) {
      const key = keyOf({ mid: agent.machine_id, sid: agent.session_id });
      const row = byKey.get(key);
      if (row?.deleted || (row?.todo && row.todo.id !== attachedId)) continue;
      candidates.set(key, row ?? {
        machine_id: agent.machine_id, session_id: agent.session_id,
        title: agent.title ?? "", cwd: agent.cwd ?? "", status: "done", started_at: agent.linked_at,
      });
    }
  }
  for (const [key, row] of byKey) {
    if (row.deleted) continue;
    if (attachedId) {
      if (row.todo?.id === attachedId) candidates.set(key, row);
    } else if (parentRef) {
      const refs = parentAddresses(row);
      const canonical = refs.find((ref) => {
        const match = byKey.get(keyOf(ref));
        return match && !match.deleted;
      }) ?? refs[0];
      if (canonical && keyOf(canonical) === keyOf(parentRef)) candidates.set(key, row);
    } else if (taskConversation) {
      if (row.assistant && !row.archived && row.session_id !== main?.sid && autoOrigin(row, background) === "task") candidates.set(key, row);
    }
  }
  candidates.set(currentKey, current);

  const newestFirst = [...candidates.values()].sort((a, b) => latestTime(b) - latestTime(a) || sessionKey(a).localeCompare(sessionKey(b)));
  const newest = newestFirst[0];
  const newestMs = latestTime(newest);
  const round = roundTag(newest) ?? roundTag(current);
  const active: RelatedSession[] = [];
  const recent: RelatedSession[] = [];
  const older: RelatedSession[] = [];
  for (const row of newestFirst) {
    const key = sessionKey(row);
    const state = relationState(row);
    const item: RelatedSession = { ...linkOf(row), key, state, machineName: machineNames.get(row.machine_id) };
    const at = latestTime(row);
    if (state !== "done") active.push(item);
    else if (key === currentKey || row === newest || round && roundTag(row) === round || at && newestMs - at <= BATCH_WINDOW_MS) recent.push(item);
    else older.push(item);
  }
  const recentAndActive = [...active, ...recent];
  const at = recentAndActive.findIndex((item) => item.key === currentKey);
  return {
    root, parent: parent ? linkOf(parent) : undefined, todo, currentKey,
    siblingsTotal: candidates.size, recentAndActive, older,
    prevSibling: recentAndActive[at - 1],
    nextSibling: recentAndActive[at + 1],
  };
}
