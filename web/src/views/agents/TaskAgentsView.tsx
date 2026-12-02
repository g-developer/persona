import { memo, useMemo } from "react";
import { t } from "../../i18n";
import { cleanWorkerTitle } from "../../lib/agent-groups";
import { buildTaskAgentsModel, type TaskDispatchedGroup } from "../../lib/agent-task-view";
import { baseName, sessionTitle } from "../../lib/format";
import { machineWithHub } from "../../lib/mesh";
import { openTodoFromTag, type Todo } from "../../lib/todos";
import { AGENTS_FOLD } from "../../lib/sidebar-api";
import { navigate } from "../../lib/router";
import type { Machine, Session } from "../../lib/types";
import { useFolded } from "../../lib/use-folded";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { useNow } from "../../ui/atoms";
import { StatusMark } from "../../ui/StatusMark";
import type { GoFn, RegFn, RowMenuFn } from "../SidebarParts";
import { InGroupFill, SessionRow, SubHeading } from "../SidebarRows";
import { GROUP_FILL } from "../SidebarTree";

interface TaskAgentsViewProps {
  sessions: readonly Session[];
  todos: readonly Todo[];
  machines: Machine[];
  reg: RegFn;
  hover: (k: string | null) => void;
  activeKey: string;
  go: GoFn;
  onRowMenu: RowMenuFn;
  onNavigate?: () => void;
  filtered: boolean;
}

const TaskTodoBranch = memo(function TaskTodoBranch({
  group,
  index,
  machines,
  reg,
  hover,
  activeKey,
  go,
  onRowMenu,
  onNavigate,
  filtered,
}: {
  group: TaskDispatchedGroup;
  index: number;
  machines: Machine[];
  reg: RegFn;
  hover: (k: string | null) => void;
  activeKey: string;
  go: GoFn;
  onRowMenu: RowMenuFn;
  onNavigate?: () => void;
  filtered: boolean;
}) {
  const allRows = [...group.recentAndActive, ...group.older];
  const holdsOpen = allRows.some((s) => `s:${s.machine_id}/${s.session_id}` === activeKey);
  const defaultOpen = filtered || group.needs > 0 || group.working > 0 || holdsOpen || (!group.isFallback && !group.todo?.done_at && index < 2);
  const [folded, toggle] = useFolded(`task-camp:${group.key}`, !defaultOpen, { holds: holdsOpen, follow: true, scope: AGENTS_FOLD });
  const [olderFolded, toggleOlder] = useFolded(`task-camp:${group.key}:older`, true, {
    holds: group.older.some((s) => `s:${s.machine_id}/${s.session_id}` === activeKey),
    all: false,
  });

  const headingTitle = group.isFallback ? t("sidebar.other_dispatched") : group.title;
  const renderWorkerRow = (s: Session) => {
    const k = `s:${s.machine_id}/${s.session_id}`;
    const machine = machineWithHub(s.machine_id, machines);
    const label = cleanWorkerTitle(sessionTitle(s), headingTitle);
    return (
      <SessionRow
        key={k}
        s={s}
        k={k}
        reg={reg}
        hover={hover}
        active={activeKey === k}
        to={{ name: "session", mid: s.machine_id, sid: s.session_id }}
        go={go}
        onMenu={onRowMenu}
        label={label}
        hint={machine}
        showTodoTag={false}
      />
    );
  };

  return (
    <div data-task-group={group.key} className="mt-1">
      <div className="flex items-center gap-1 px-2 py-0.5">
        <button
          type="button"
          aria-expanded={!folded}
          onClick={toggle}
          className="touch-hit flex min-w-0 flex-1 items-center gap-1 rounded-[5px] py-0.5 text-left text-submeta font-semibold text-ink-2 hover:text-ink"
        >
          <Icon
            name="chevron"
            size={10}
            stroke={2.4}
            className="shrink-0 text-ink-3 transition-transform"
            style={{ transform: folded ? "rotate(-90deg)" : "none" }}
          />
          {group.needs > 0 ? (
            <StatusMark state="needs_you" size="sm" />
          ) : group.working > 0 ? (
            <StatusMark state="working" size="sm" />
          ) : null}
          <span className="min-w-0 truncate" title={headingTitle}>{headingTitle}</span>
        </button>
        {group.todo && (
          <button
            type="button"
            title={t("sidebar.open_todo")}
            aria-label={t("sidebar.open_todo")}
            onClick={(e) => {
              e.stopPropagation();
              openTodoFromTag(group.todo!.id, navigate, onNavigate);
            }}
            className="touch-hit flex size-5 shrink-0 items-center justify-center rounded-[5px] text-ink-3 hover:bg-hover hover:text-ink-2"
          >
            <Icon name="arrowRight" size={11} stroke={2} />
          </button>
        )}
        <span className="shrink-0 text-[11px] tabular-nums text-ink-3">
          {group.working > 0 ? t("sidebar.task_active_ratio", { active: group.working, total: group.total }) : group.total}
        </span>
      </div>
      {!folded && (
        <div className="sidebar-indent">
          <InGroupFill.Provider value>
            <div className={GROUP_FILL}>
              {group.recentAndActive.map(renderWorkerRow)}
            </div>
          </InGroupFill.Provider>
          {group.older.length > 0 && (
            <div className="mt-0.5">
              <SubHeading
                label={t("sidebar.older_batches", { count: group.older.length })}
                folded={olderFolded}
                onToggle={toggleOlder}
              />
              {!olderFolded && (
                <InGroupFill.Provider value>
                  <div className={GROUP_FILL}>
                    {group.older.map(renderWorkerRow)}
                  </div>
                </InGroupFill.Provider>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
});

export const TaskAgentsView = memo(function TaskAgentsView({
  sessions,
  todos,
  machines,
  reg,
  hover,
  activeKey,
  go,
  onRowMenu,
  onNavigate,
  filtered,
}: TaskAgentsViewProps) {
  const now = useNow(60_000, true);
  const model = useMemo(
    () => buildTaskAgentsModel({ sessions, todos, now, activeKey }),
    [sessions, todos, now, activeKey],
  );
  const localHolds = [...model.localRecent, ...model.localEarlier].some((s) => `s:${s.machine_id}/${s.session_id}` === activeKey);
  const [localFolded, toggleLocal] = useFolded("task-camp:local", !(filtered || model.localNeeds > 0 || model.localWorking > 0 || localHolds || model.localRecent.length > 0), { holds: localHolds, follow: true, scope: AGENTS_FOLD });
  const [earlierFolded, toggleEarlier] = useFolded("task-camp:local:earlier", true, {
    holds: model.localEarlier.some((s) => `s:${s.machine_id}/${s.session_id}` === activeKey),
    all: false,
  });

  const renderLocalRow = (s: Session) => {
    const k = `s:${s.machine_id}/${s.session_id}`;
    const where = [machineWithHub(s.machine_id, machines), s.space_name || baseName(s.cwd)].filter(Boolean).join(" · ");
    return (
      <SessionRow
        key={k}
        s={s}
        k={k}
        reg={reg}
        hover={hover}
        active={activeKey === k}
        to={{ name: "session", mid: s.machine_id, sid: s.session_id }}
        go={go}
        onMenu={onRowMenu}
        hint={where}
        showTodoTag={false}
      />
    );
  };

  return (
    <div data-task-agents-view className="flex flex-col gap-1">
      {model.dispatched.length > 0 && (
        <section data-camp="dispatched" aria-label={t("sidebar.camp_dispatched")}>
          <div className="flex items-center justify-between px-2 pt-1 pb-0.5 text-[11px] font-semibold text-ink-3">
            <span>{t("sidebar.camp_dispatched")}</span>
            <span className="tabular-nums">
              {model.dispatchedWorking > 0 ? t("sidebar.task_active_ratio", { active: model.dispatchedWorking, total: model.dispatchedTotal }) : model.dispatchedTotal}
            </span>
          </div>
          {model.dispatched.map((group, idx) => (
            <TaskTodoBranch
              key={group.key}
              group={group}
              index={idx}
              machines={machines}
              reg={reg}
              hover={hover}
              activeKey={activeKey}
              go={go}
              onRowMenu={onRowMenu}
              onNavigate={onNavigate}
              filtered={filtered}
            />
          ))}
        </section>
      )}

      {model.localTotal > 0 && (
        <section data-camp="local" aria-label={t("sidebar.camp_local")} className={cx(model.dispatched.length > 0 && "mt-2 border-t border-line/70 pt-1.5")}>
          <SubHeading
            label={t("sidebar.camp_local")}
            folded={localFolded}
            onToggle={toggleLocal}
            tally={
              <span className="shrink-0 text-[11px] tabular-nums text-ink-3">
                {model.localWorking > 0 ? t("sidebar.task_active_ratio", { active: model.localWorking, total: model.localTotal }) : model.localTotal}
              </span>
            }
          />
          {!localFolded && (
            <div>
              {model.localRecent.length > 0 && (
                <InGroupFill.Provider value>
                  <div className={GROUP_FILL}>
                    {model.localRecent.map(renderLocalRow)}
                  </div>
                </InGroupFill.Provider>
              )}
              {model.localEarlier.length > 0 && (
                <div className="mt-0.5">
                  <SubHeading
                    label={t("sidebar.earlier_local_sessions", { count: model.localEarlier.length })}
                    folded={earlierFolded}
                    onToggle={toggleEarlier}
                  />
                  {!earlierFolded && (
                    <InGroupFill.Provider value>
                      <div className={GROUP_FILL}>
                        {model.localEarlier.map(renderLocalRow)}
                      </div>
                    </InGroupFill.Provider>
                  )}
                </div>
              )}
            </div>
          )}
        </section>
      )}
    </div>
  );
});
