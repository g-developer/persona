import { isAtsTaskSession } from "./agent-groups";
import { activityOf, stateOf } from "./format";
import { timeMs } from "./times";
import type { Todo } from "./todos";
import type { Session } from "./types";

const BATCH_WINDOW_MS = 90 * 60 * 1000;
const LOCAL_RECENT_WINDOW_MS = 24 * 60 * 60 * 1000;
const LOCAL_RECENT_CAP = 5;

const roundTag = (s: Session) => /(?:^|[^A-Za-z0-9])(R\d{1,2})(?=[^0-9A-Za-z]|$)/i.exec(s.title)?.[1].toUpperCase();
const latestTime = (s: Session) => timeMs(s.updated_at) || timeMs(s.started_at);
const sessionKey = (s: Session) => `${s.machine_id}/${s.session_id}`;

export function isAttentionSession(s: Session): "needs_you" | "working" | "done" {
  const act = activityOf(s);
  const st = stateOf(s);
  if (act === "needs_you" || st === "needs_you") return "needs_you";
  if (act === "working" || st === "working" || s.starting) return "working";
  return "done";
}

function titleTokens(text: string): Set<string> {
  const out = new Set<string>();
  const lower = text.toLowerCase();
  for (const m of lower.matchAll(/[a-z0-9_]{3,}/g)) {
    const tok = m[0];
    if (tok !== "ats" && tok !== "todo" && tok !== "final" && tok !== "review" && tok !== "track") out.add(tok);
  }
  for (const m of lower.matchAll(/[\u4e00-\u9fff]{2,}/g)) {
    const seq = m[0];
    for (let i = 0; i <= seq.length - 2; i++) {
      const bi = seq.slice(i, i + 2);
      if (!/^(?:的|与|及|和|只读|正式|独立|评审|复评|终审|仲裁|任务|待办|补派)$/.test(bi)) out.add(bi);
    }
  }
  return out;
}

export interface TaskDispatchedGroup {
  key: string;
  title: string;
  todo?: Todo;
  isFallback?: boolean;
  recentAndActive: Session[];
  older: Session[];
  working: number;
  needs: number;
  total: number;
  latestMs: number;
}

export interface TaskAgentsModel {
  dispatched: TaskDispatchedGroup[];
  dispatchedTotal: number;
  dispatchedWorking: number;
  dispatchedNeeds: number;
  localRecent: Session[];
  localEarlier: Session[];
  localTotal: number;
  localWorking: number;
  localNeeds: number;
}

export function buildTaskAgentsModel({
  sessions,
  todos,
  now,
  activeKey,
}: {
  sessions: readonly Session[];
  todos: readonly Todo[];
  now: number;
  activeKey: string;
}): TaskAgentsModel {
  const todoById = new Map<string, Todo>();
  const todoByAgentKey = new Map<string, Todo>();
  const todoTokenCache = new Map<string, Set<string>>();
  const atsTodos: Todo[] = [];

  for (const td of todos) {
    todoById.set(td.id, td);
    const hasAts = Boolean(td.origin) || (td.agents ?? []).some((a) => (a.cwd ?? "").includes("/worktrees/task_"));
    if (hasAts) {
      atsTodos.push(td);
      todoTokenCache.set(td.id, titleTokens(td.title));
    }
    for (const ag of td.agents ?? []) {
      const k = `${ag.machine_id}/${ag.session_id}`;
      const existing = todoByAgentKey.get(k);
      if (!existing || (!td.done_at && existing.done_at)) todoByAgentKey.set(k, td);
    }
  }

  const resolveTodoForSession = (s: Session): Todo | undefined => {
    if (s.todo?.id) return todoById.get(s.todo.id);
    const rev = todoByAgentKey.get(sessionKey(s));
    if (rev) return rev;
    const explicitId = /\b(todo_[a-f0-9]+)\b/i.exec(s.title ?? "")?.[1];
    if (explicitId && todoById.has(explicitId)) return todoById.get(explicitId);
    if (!isAtsTaskSession(s) || !s.title) return undefined;
    const tokens = titleTokens(s.title);
    if (tokens.size < 2) return undefined;
    let best: Todo | undefined;
    let bestScore = 0;
    for (const td of atsTodos) {
      const tdTokens = todoTokenCache.get(td.id);
      if (!tdTokens) continue;
      let overlap = 0;
      for (const tok of tokens) if (tdTokens.has(tok)) overlap++;
      if (overlap >= 2) {
        const bonus = td.done_at ? 0 : 0.5;
        if (overlap + bonus > bestScore) {
          bestScore = overlap + bonus;
          best = td;
        }
      }
    }
    return best;
  };

  const buckets = new Map<string, { todo?: Todo; title: string; sessions: Session[]; isFallback?: boolean }>();
  const localAll: Session[] = [];

  for (const s of sessions) {
    if (s.assistant || s.deleted) continue;
    const matched = resolveTodoForSession(s);
    if (matched) {
      let b = buckets.get(matched.id);
      if (!b) {
        b = { todo: matched, title: matched.title, sessions: [] };
        buckets.set(matched.id, b);
      }
      b.sessions.push(s);
      continue;
    }
    if (s.todo?.id) {
      const id = s.todo.id;
      let b = buckets.get(id);
      if (!b) {
        b = { title: s.todo.title || id, sessions: [] };
        buckets.set(id, b);
      }
      b.sessions.push(s);
      continue;
    }
    if (isAtsTaskSession(s) || s.started_by_persona === true) {
      const fallbackKey = "__other_dispatched__";
      let b = buckets.get(fallbackKey);
      if (!b) {
        b = { title: "", sessions: [], isFallback: true };
        buckets.set(fallbackKey, b);
      }
      b.sessions.push(s);
      continue;
    }
    localAll.push(s);
  }

  let dispatchedTotal = 0;
  let dispatchedWorking = 0;
  let dispatchedNeeds = 0;

  const dispatched: TaskDispatchedGroup[] = [...buckets.entries()].map(([key, bucket]) => {
    const newestFirst = [...bucket.sessions].sort((a, b) => latestTime(b) - latestTime(a) || sessionKey(a).localeCompare(sessionKey(b)));
    const newest = newestFirst[0]!;
    const newestMs = latestTime(newest);
    const latestRound = roundTag(newest);
    const active: Session[] = [];
    const recent: Session[] = [];
    const older: Session[] = [];
    let working = 0;
    let needs = 0;

    for (const s of newestFirst) {
      const att = isAttentionSession(s);
      const isOpen = `s:${sessionKey(s)}` === activeKey;
      const at = latestTime(s);
      if (att === "needs_you") needs++;
      else if (att === "working") working++;

      if (att !== "done") {
        active.push(s);
      } else if (
        isOpen
        || s === newest
        || (!bucket.isFallback && latestRound && roundTag(s) === latestRound)
        || (at > 0 && newestMs - at <= BATCH_WINDOW_MS)
      ) {
        recent.push(s);
      } else {
        older.push(s);
      }
    }

    dispatchedTotal += newestFirst.length;
    dispatchedWorking += working;
    dispatchedNeeds += needs;

    return {
      key,
      title: bucket.title,
      todo: bucket.todo,
      isFallback: bucket.isFallback,
      recentAndActive: [...active, ...recent],
      older,
      working,
      needs,
      total: newestFirst.length,
      latestMs: newestMs,
    };
  });

  dispatched.sort((a, b) =>
    Number(Boolean(a.isFallback)) - Number(Boolean(b.isFallback))
    || Number(b.needs > 0) - Number(a.needs > 0)
    || Number(b.working > 0) - Number(a.working > 0)
    || Number(Boolean(a.todo?.done_at)) - Number(Boolean(b.todo?.done_at))
    || b.latestMs - a.latestMs
    || a.key.localeCompare(b.key),
  );

  localAll.sort((a, b) => {
    const rank = (s: Session) => {
      const att = isAttentionSession(s);
      return att === "needs_you" ? 0 : att === "working" ? 1 : 2;
    };
    return rank(a) - rank(b) || latestTime(b) - latestTime(a) || sessionKey(a).localeCompare(sessionKey(b));
  });

  const localRecent: Session[] = [];
  const localEarlier: Session[] = [];
  let localWorking = 0;
  let localNeeds = 0;

  for (const s of localAll) {
    const att = isAttentionSession(s);
    if (att === "needs_you") localNeeds++;
    else if (att === "working") localWorking++;
    const isOpen = `s:${sessionKey(s)}` === activeKey;
    const at = latestTime(s);
    const isWithinDay = at > 0 && now - at <= LOCAL_RECENT_WINDOW_MS;
    if (att !== "done" || isOpen || (isWithinDay && localRecent.length < LOCAL_RECENT_CAP)) {
      localRecent.push(s);
    } else {
      localEarlier.push(s);
    }
  }

  return {
    dispatched,
    dispatchedTotal,
    dispatchedWorking,
    dispatchedNeeds,
    localRecent,
    localEarlier,
    localTotal: localAll.length,
    localWorking,
    localNeeds,
  };
}
