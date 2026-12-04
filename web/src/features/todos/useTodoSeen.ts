import { useCallback, useEffect, useRef } from "react";
import { t } from "../../i18n";
import { credentialOwner, errorText } from "../../lib/api";
import { getState, useStore } from "../../lib/store";
import { timeMs } from "../../lib/times";
import { isFinishedUnseen } from "../../lib/todo-details";
import { setTodoSeen, todoSeenOn } from "../../lib/todo-seen";
import { triage } from "../../lib/todo-triage";
import type { SessionLookup, Todo } from "../../lib/todos";
import { toast } from "../../ui/atoms";

import type { useTodoProjection } from "./useTodoProjection";

export function useTodoSeen({
  owner, todos, lookup, selectedId, boardOn, projection, layoutReady,
}: {
  owner: string;
  todos: Todo[];
  lookup: SessionLookup;
  selectedId?: string;
  boardOn: boolean;
  layoutReady: boolean;
  projection: ReturnType<typeof useTodoProjection>;
}) {
  const { restored, superseded, sectionOf, todosById } = projection;
  // Got it acknowledges a finished turn (#5707). The hub keeps the receipt for every device and Undo clears it.
  const seenOn = useStore((s) => todoSeenOn(s.features));
  // Opening a finished to-do counts as seeing it. Wait until the user leaves so its row stays put while they read.
  const seenOnLeave = useRef<string | undefined>(undefined);
  // to-dos the user pressed Got it on here: their own choice (and its Undo) stands, leaving one marks nothing
  const decided = useRef(new Set<string>());
  // what the rows' callback reads when it runs, so it stays the same function and a push re-renders no row
  const seenInputs = useRef({ todos, lookup, restored, superseded, sectionOf });
  seenInputs.current = { todos, lookup, restored, superseded, sectionOf };
  const onSeen = useCallback(async (id: string) => {
    const failed = (error: unknown) => {
      if (owner === credentialOwner()) toast(t("todos.action_failed", { error: errorText(error) }), "error");
    };
    const { todos: list, lookup: look, restored: back, superseded: sup } = seenInputs.current;
    const td = list.find((x) => x.id === id);
    const after = td ? timeMs(td.view?.since) || triage(td, look, Date.now(), back.get(id) ?? 0, sup.has(id)).last : 0;
    decided.current.add(id);
    if (seenOnLeave.current === id) seenOnLeave.current = undefined;
    try {
      if (await setTodoSeen(id, true, after, td?.manager)) {
        toast(t(td?.view ? "todos.seen_acknowledged" : "todos.seen_moved"), "ok", {
          label: t("lib-agents.undo"), run: () => {
            if (owner === credentialOwner()) void setTodoSeen(id, false, 0, td?.manager).catch(failed);
          },
        });
      }
    } catch (error) {
      failed(error);
    }
  }, [owner]);
  const markDecidedUnseen = useCallback((id: string) => {
    decided.current.add(id);
    if (seenOnLeave.current === id) seenOnLeave.current = undefined;
  }, []);
  // Board is read-only: track a to-do opened while on Board so closing it (even via a URL change that drops
  // view=board before selectedId clears) never arms or fires the automatic seen-on-leave write.
  const boardOpenedId = useRef<string | undefined>(undefined);
  if (boardOn && selectedId !== undefined) {
    boardOpenedId.current = selectedId;
    if (seenOnLeave.current === selectedId) seenOnLeave.current = undefined;
  } else if (!boardOn && selectedId !== boardOpenedId.current) {
    boardOpenedId.current = undefined;
  }
  const openedFromBoard = boardOn || (selectedId !== undefined && boardOpenedId.current === selectedId);
  const selected = selectedId === undefined ? undefined : todosById.get(selectedId);
  const openedUnseen = layoutReady && seenOn && !openedFromBoard && selected !== undefined &&
    isFinishedUnseen(selected, sectionOf.get(selected.id));
  useEffect(() => {
    if (selectedId === undefined) return;
    if (openedUnseen && !decided.current.has(selectedId)) seenOnLeave.current = selectedId;
    else if (seenOnLeave.current === selectedId) seenOnLeave.current = undefined;
  }, [openedUnseen, selectedId]);
  useEffect(() => {
    const id = selectedId;
    return () => {
      if (id === undefined || seenOnLeave.current !== id || boardOpenedId.current === id) return;
      seenOnLeave.current = undefined;
      // A hub update can arrive as the detail closes. Check the current row before writing its receipt.
      const { todos: current, features } = getState();
      const todo = current.find((row) => row.id === id);
      if (!todo || !todoSeenOn(features)) return;
      const { lookup: look, restored: back, superseded: sup, sectionOf: sections } = seenInputs.current;
      const section = sections.get(id) ?? triage(todo, look, Date.now(), back.get(id) ?? 0, sup.has(id)).section;
      if (isFinishedUnseen(todo, section)) {
        void setTodoSeen(id, true).catch(() => {}); // A failed quiet receipt leaves the row unread.
      }
    };
  }, [selectedId]);

  return { seenOn, onSeen, markDecidedUnseen };
}
