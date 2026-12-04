// @vitest-environment jsdom
// #5707: Got it on a Just finished row files the to-do under Check and close at once (before the hub answers), still open
// and never under Done, since nobody closed it (#19378); the hub keeps the mark
// (PUT …/seen) and the toast's Undo takes it off (DELETE). Opening a Just finished to-do and leaving it counts as seeing
// it, without a word. A hub without `todo_seen` gets neither. Unfinished to-dos start open, above Just finished. Got it
// sits at the end of the row's status line, not on a line of its own, and its press never opens the to-do (#6578). The
// hub is faked; the data made up.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { todoID } from "../lib/ids-wire";
import type { Todo, TodoBoardProjection } from "../lib/todos";

vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

const api = vi.fn(async (_path: string, _init?: unknown): Promise<unknown> => ({}));
vi.mock("../lib/api", async (orig) => ({
  ...(await orig<typeof import("../lib/api")>()),
  api: (path: string, init?: unknown) => api(path, init),
}));

const { getState, reset } = await import("../lib/store");
const { TodosView } = await import("./Todos");
const { Toasts } = await import("../ui/atoms");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

const iso = (agoMs: number) => new Date(Date.now() - agoMs).toISOString();
const notes: Todo = { id: "notes", title: "Write the release notes", origin: "conv", created_at: iso(7_200_000), updated_at: iso(3_600_000), done_at: null,
  agents: [{ machine_id: "m", session_id: "notes" }] } as Todo;
const noteSession = { machine_id: "m", session_id: "notes", state: "unread", status: "idle", updated_at: iso(3_600_000) };
const nas: Todo = { id: "nas", title: "Back up the NAS", created_at: iso(7_200_000), updated_at: iso(3_600_000), done_at: null, agents: [] } as Todo;
const delivered = {
  ...notes,
  done_at: notes.updated_at,
  view: { phase: "needs_you", section: "needs_you", reason: "finished_unseen", since: notes.updated_at, rank: 0 },
} satisfies Todo;

const seed = (patch: Record<string, unknown>) => Object.assign(getState() as unknown as Record<string, unknown>, patch);
const before = { ...getState() };

async function render(features: string[], selectedId?: string, items: Todo[] = [notes, nas]) {
  seed({ todos: items, todosLoaded: true, sessions: { m: [noteSession] }, interactions: [], answered: {}, features });
  await act(async () => root.render(<><TodosView selectedId={selectedId} /><Toasts /></>));
  await flush();
}

async function renderProjected(todo: Todo, selectedId?: string, key: "needs_you" | "pending_review" = "needs_you") {
  const board: TodoBoardProjection = {
    status_groups: [{ key, total_count: 1, visible_count: 1, entries: [{ todo_id: todoID(todo.id) }] }],
    direction_groups: [],
    sidebar_tree: [],
    counts: { needs_you: 0, pending_review: 0, waiting: 0, can_wait: 0, in_progress: 0,
      todo: 0, someday: 0, done: 0, cancelled: 0, open_total: 1, [key]: 1 },
  };
  seed({ assistant: { machine_id: "m", main: "main", conversations: [], todos_v2: true }, todoBoard: board });
  await render(["todo_view", "todo_seen"], selectedId, [todo]);
}

beforeEach(() => {
  api.mockReset();
  api.mockImplementation(async (path: string, init?: unknown) => {
    const method = (init as { method?: string } | undefined)?.method;
    if (path === "/todos/notes/seen") {
      const current = getState().todos.find((x) => x.id === "notes") ?? notes;
      const seen = method === "PUT";
      return { todo: { ...current, seen_at: seen ? new Date().toISOString() : undefined,
        ...(current.view && { view: { ...current.view, seen } }) } };
    }
    if (path === "/todos") return { todos: getState().todos, board: getState().todoBoard };
    return {};
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  reset();
  seed(before);
});

const section = (name: string) => host.querySelector(`[data-testid=todo-section][data-section=${name}]`);
const sections = () => [...host.querySelectorAll<HTMLElement>("[data-testid=todo-section]")].map((s) => s.dataset.section);
const seenCalls = (method: string) => api.mock.calls.filter(([path, init]) => path === "/todos/notes/seen" && (init as { method?: string })?.method === method);

describe("seen to-dos (#5707)", () => {
  it("lists the unfinished to-do open above Just finished", async () => {
    await render(["todo_seen"]);
    expect(sections()).toEqual(["other", "just_done"]);
    expect(section("other")?.querySelector("button[aria-expanded]")?.getAttribute("aria-expanded")).toBe("true");
  });

  it("Got it files the row under Check and close at once, open, the hub keeps it, and Undo puts it back", async () => {
    await render(["todo_seen"]);
    const gotIt = section("just_done")!.querySelector<HTMLButtonElement>("[data-testid=todo-seen]")!;
    expect(gotIt.textContent).toBe(t("todos.seen"));
    const finish = api.getMockImplementation()!;
    let release!: () => void;
    const held = new Promise<void>((done) => { release = done; });
    api.mockImplementation(async (path, init) => {
      if (path.endsWith("/seen")) await held;
      return finish(path, init);
    });
    const said = () => (document.body.textContent ?? "").split(t("todos.seen_moved")).length;
    const beforeClick = said();
    await act(async () => gotIt.click());
    expect(said()).toBe(beforeClick);
    // moved before the hub's answer is in: open, in Check and close, and not in Done
    expect(section("just_done")).toBeNull();
    expect(section("check")?.getAttribute("data-todos")).toBe("1");
    expect(section("check")?.querySelector("[data-testid=todo-triage-row][data-id=notes]")).not.toBeNull();
    expect(section("done")).toBeNull();
    // the header still counts it open, with the other open to-do, and nothing done
    expect(host.querySelector("[data-testid=todos-summary]")?.textContent).toBe(t("todos.summary_triage", { open: 2, parked: 0, shelved: 0, done: 0, cancelled: 0 }));
    await act(async () => release());
    await flush();
    expect(seenCalls("PUT")).toHaveLength(1);
    expect(getState().todos.find((x) => x.id === "notes")?.seen_at).toBeTruthy();

    const undo = [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("lib-agents.undo"))!;
    expect(document.body.textContent).toContain(t("todos.seen_moved"));
    await act(async () => undo.click());
    await flush();
    expect(seenCalls("DELETE")).toHaveLength(1);
    expect(getState().todos.find((x) => x.id === "notes")?.seen_at ?? null).toBeNull();
    expect(section("just_done")?.querySelector("[data-testid=todo-triage-row][data-id=notes]")).not.toBeNull();
  });

  it("draws Got it at the end of the row's second line, adding no line, and its press never opens the to-do (#6578)", async () => {
    const row = () => section("just_done")?.querySelector<HTMLElement>("[data-testid=todo-triage-row][data-id=notes] > [data-todo]");
    const lines = () => row()!.querySelector("[data-testid=todo-row-line2]")!.parentElement!.children.length;
    await render(["locale"]);
    const without = lines();
    await act(async () => root.unmount());
    root = createRoot(host);
    await render(["todo_seen"]);
    const gotIt = row()!.querySelector<HTMLButtonElement>("[data-testid=todo-seen]")!;
    const line = row()!.querySelector("[data-testid=todo-row-line2]")!;
    expect(gotIt.closest("[data-testid=todo-row-line2]")).toBe(line);
    expect(line.lastElementChild?.contains(gotIt)).toBe(true);
    expect(line.textContent).toContain(t("todos.seen"));
    expect(lines()).toBe(without);

    history.replaceState(null, "", "/todos");
    // Enter on Got it is its own (the browser turns it into Got it's click), never the row's
    await act(async () => gotIt.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })));
    expect(location.search).toBe("");
    await act(async () => gotIt.click());
    expect(location.search).toBe("");
    expect(section("check")?.getAttribute("data-todos")).toBe("1");
    // the row under it does open a to-do on a click
    await act(async () => section("other")!.querySelector<HTMLElement>("[data-id=nas] [data-testid=todo-row-open]")!.click());
    expect(location.search).toBe("?id=nas");
    history.replaceState(null, "", "/");
  });

  it("puts the row back and says so when the hub refuses", async () => {
    api.mockImplementation(async (path: string) => {
      if (path === "/todos/notes/seen") throw new Error("hub unavailable");
      return {};
    });
    await render(["todo_seen"]);
    const confirmations = () => (document.body.textContent ?? "").split(t("todos.seen_moved")).length;
    const beforeClick = confirmations();
    await act(async () => section("just_done")!.querySelector<HTMLButtonElement>("[data-testid=todo-seen]")!.click());
    await flush();
    expect(section("just_done")?.querySelector("[data-id=notes]")).not.toBeNull();
    expect(document.body.textContent).toContain("hub unavailable");
    expect(confirmations()).toBe(beforeClick);
  });

  it("opening a Just finished to-do and leaving it marks it seen, quietly", async () => {
    await render(["todo_seen"], "notes");
    // still where it was while it is open
    expect(section("just_done")?.querySelector("[data-id=notes]")).not.toBeNull();
    expect(seenCalls("PUT")).toHaveLength(0);
    // toasts outlive a test: count what is said from here on
    const said = () => (document.body.textContent ?? "").split(t("todos.seen_moved")).length;
    const saidBefore = said();
    await act(async () => root.render(<><TodosView /><Toasts /></>));
    await flush();
    expect(seenCalls("PUT")).toHaveLength(1);
    expect(said()).toBe(saidBefore);
    // an open one is no Just finished: opening and leaving it marks nothing
    api.mockClear();
    await act(async () => root.render(<><TodosView selectedId="nas" /><Toasts /></>));
    await act(async () => root.render(<><TodosView /><Toasts /></>));
    await flush();
    expect(api.mock.calls.filter(([path]) => path.endsWith("/seen"))).toHaveLength(0);
  });

  it("an Undo stands: leaving a to-do whose Got it was undone marks nothing", async () => {
    await render(["todo_seen"], "notes");
    await act(async () => section("just_done")!.querySelector<HTMLButtonElement>("[data-testid=todo-seen]")!.click());
    await flush();
    const undo = [...document.querySelectorAll<HTMLButtonElement>("button")].filter((b) => b.textContent === t("lib-agents.undo")).pop()!;
    await act(async () => undo.click());
    await flush();
    expect(seenCalls("PUT")).toHaveLength(1);
    expect(seenCalls("DELETE")).toHaveLength(1);
    await act(async () => root.render(<><TodosView /><Toasts /></>));
    await flush();
    expect(seenCalls("PUT")).toHaveLength(1);
  });

  it("never offers to file a supervised delivery that still needs acceptance", async () => {
    const supervised = { ...notes, supervision: { supervisor: "main", state: "pending_review" } } as Todo;
    await render(["todo_seen"], "notes", [supervised, nas]);
    expect(section("just_done")?.querySelector("[data-id=notes]")).not.toBeNull();
    // Got it would promise "Moved to Check and close", but Seen is not acceptance (#5732).
    expect(section("just_done")?.querySelector("[data-testid=todo-seen]")).toBeNull();
    await act(async () => root.render(<><TodosView /><Toasts /></>));
    await flush();
    expect(seenCalls("PUT")).toHaveLength(1);
    expect(section("just_done")?.querySelector("[data-id=notes]")).not.toBeNull();
    expect(section("done")).toBeNull();
  });

  it("offers nothing when the hub keeps no seen marks", async () => {
    await render(["locale"], "notes");
    expect(host.querySelector("[data-testid=todo-seen]")).toBeNull();
    await act(async () => root.render(<><TodosView /><Toasts /></>));
    await flush();
    expect(api.mock.calls.filter(([path]) => path.endsWith("/seen"))).toHaveLength(0);
  });
});

describe("seen to-dos with a server board", () => {
  const row = () => host.querySelector<HTMLElement>("[data-todo=notes]")!;
  const gotIt = () => row().querySelector<HTMLButtonElement>("[data-testid=todo-seen]");
  const markSeenMenuItem = async () => {
    await act(async () => row().querySelector<HTMLButtonElement>("[data-testid=todo-row-menu-btn]")!.click());
    await flush();
    expect(document.querySelector("[role=menu]")).not.toBeNull();
    return [...document.querySelectorAll<HTMLButtonElement>("[role=menuitem]")]
      .find((item) => item.textContent?.trim() === t("todos.v2_menu_mark_seen"));
  };
  const leave = async () => {
    await act(async () => root.render(<><TodosView /><Toasts /></>));
    await flush();
  };

  it("offers Got it on an unread delivery in Needs you and saves the mark", async () => {
    await renderProjected(delivered);
    expect(section("waiting")?.contains(row())).toBe(true);
    expect(row().textContent).toContain(t("todos.completed_unread"));
    expect(gotIt()?.textContent).toBe(t("todos.seen"));
    await act(async () => gotIt()!.click());
    expect(seenCalls("PUT")).toHaveLength(1);
    expect(gotIt()).toBeNull();
  });

  it("marks an unread delivery in Needs you from its row menu", async () => {
    await renderProjected(delivered);
    const markSeen = await markSeenMenuItem();
    expect(markSeen).toBeDefined();
    await act(async () => markSeen!.click());
    expect(seenCalls("PUT")).toHaveLength(1);
  });

  it("marks an unread delivery in Needs you quietly only after leaving it", async () => {
    await renderProjected({
      ...delivered, done_by: "review", supervision: { supervisor: "main", state: "accepted" },
    }, "notes");
    const confirmations = () => (document.body.textContent ?? "").split(t("todos.seen_acknowledged")).length;
    const beforeLeaving = confirmations();
    expect(seenCalls("PUT")).toHaveLength(0);
    await leave();
    expect(seenCalls("PUT")).toHaveLength(1);
    expect(confirmations()).toBe(beforeLeaving);
  });

  it.each([
    ["already seen", { ...delivered, view: { ...delivered.view, seen: true } }],
    ["seen with a stale view", { ...delivered, seen_at: delivered.view.since }],
    ["waiting on a decision", { ...notes, view: { ...delivered.view, reason: "owner_decides" } }],
  ] satisfies [string, Todo][])("offers no Seen action and writes no receipt for a row %s", async (_label, todo) => {
    await renderProjected(todo, "notes");
    expect(gotIt()).toBeNull();
    expect(await markSeenMenuItem()).toBeUndefined();
    await leave();
    expect(seenCalls("PUT")).toHaveLength(0);
  });

  it("keeps filing actions off a supervised delivery awaiting acceptance", async () => {
    await renderProjected({
      ...delivered, done_at: null, supervision: { supervisor: "main", state: "pending_review" },
    });
    expect(gotIt()).toBeNull();
    expect(await markSeenMenuItem()).toBeUndefined();
  });

  it("does not mark seen from a pending-review group while the view reports ongoing work", async () => {
    await renderProjected({
      ...notes, view: { phase: "working", section: "working", reason: "persona_working", rank: 0 },
    }, "notes", "pending_review");
    expect(section("just_done")?.contains(row())).toBe(true);
    expect(gotIt()).toBeNull();
    expect(await markSeenMenuItem()).toBeUndefined();
    await leave();
    expect(seenCalls("PUT")).toHaveLength(0);
  });

  it("does not send another receipt when the delivery is marked seen elsewhere while open", async () => {
    await renderProjected(delivered, "notes");
    await renderProjected({ ...delivered, view: { ...delivered.view, seen: true } }, "notes");
    await leave();
    expect(seenCalls("PUT")).toHaveLength(0);
  });

  it("checks the latest receipt when a delivery is marked seen as its detail closes", async () => {
    await renderProjected(delivered, "notes");
    await renderProjected({ ...delivered, view: { ...delivered.view, seen: true } });
    expect(seenCalls("PUT")).toHaveLength(0);
  });
});
