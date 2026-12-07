// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DerivedChatsPopover } from "./DerivedChatsPopover";
import type { Session } from "../../lib/types";

const { loadOlderClosedMock, stateBox } = vi.hoisted(() => ({
  loadOlderClosedMock: vi.fn(),
  stateBox: {
    current: {
      sessions: {
        m1: [
          {
            machine_id: "m1",
            session_id: "w1",
            title: "nas-compat-filter",
            parent_session_id: "conv1",
            state: "working",
            updated_at: "2026-12-04T11:50:00Z",
          },
        ],
      },
      sessionSummaries: [],
      todos: [
        {
          id: "td1",
          title: "修复NAS实机4项兼容与过滤缺口",
          done_at: "",
          created_at: "2026-12-04T11:00:00Z",
          conversation_id: "conv1",
        },
      ],
      machines: [{ id: "m1", name: "M1", online: true }],
      assistant: { main: "main", machine_id: "m1" },
      closedCursors: {} as Record<string, { has_more?: boolean; next_cursor?: string }>,
      closedLoading: false,
      closedError: null as string | null,
    } as Record<string, unknown>,
  },
}));

vi.mock("../../features/todos/closed-history", () => ({
  loadOlderClosed: (...args: unknown[]) => loadOlderClosedMock(...args),
}));

vi.mock("../../lib/store", () => ({
  useStore: (sel: (s: Record<string, unknown>) => unknown) => sel(stateBox.current),
}));

vi.mock("../../lib/use-child-sessions", () => ({
  useChildSessions: () => ({ rows: [] }),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("DerivedChatsPopover", () => {
  let host: HTMLDivElement;
  let anchor: HTMLButtonElement;
  let root: Root;

  beforeEach(() => {
    loadOlderClosedMock.mockReset();
    stateBox.current.closedCursors = {};
    stateBox.current.closedLoading = false;
    stateBox.current.closedError = null;
    host = document.createElement("div");
    anchor = document.createElement("button");
    anchor.getBoundingClientRect = () => ({ left: 0, top: 100, right: 240, bottom: 132, width: 240, height: 32, x: 0, y: 100, toJSON() {} });
    document.body.append(host, anchor);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    anchor.remove();
  });

  it("renders localized labels without raw translation keys and clips overflowing tabs inside the popover", async () => {
    const conv: Session = {
      machine_id: "m1",
      session_id: "conv1",
      title: "1204 | 探索 | 核查音乐刮削技能发布状态",
      assistant: true,
      cwd: "",
      status: "idle",
      state: "idle",
      updated_at: "2026-12-04T11:50:00Z",
    };

    await act(async () => {
      root.render(
        <DerivedChatsPopover
          open
          onClose={() => {}}
          anchor={anchor}
          target={{ kind: "conversation", conversation: conv }}
          conversations={[conv]}
          activeKey="j:conv1"
        />,
      );
    });

    const dialog = document.body.querySelector<HTMLElement>("[data-derived-chats]");
    expect(dialog).not.toBeNull();
    expect(dialog?.className).toContain("overflow-hidden");
    expect(dialog?.textContent).not.toContain("assistant-history.");
    expect(dialog?.textContent).toContain("进行中");
    expect(dialog?.textContent).toContain("关联待办");
    expect(dialog?.textContent).toContain("全部");
    expect(dialog?.textContent).toContain("派生 Agent");
    expect(dialog?.textContent).toContain("查看关联待办");

    const tabs = dialog?.querySelector<HTMLElement>("[data-derived-filter-tabs]");
    expect(tabs?.className).toContain("overflow-x-auto");
    expect(tabs?.className).toContain("min-w-0");
  });

  it("defaults to active tab even for historical-only derived work, reveals history on Show all, and auto-loads older closed todos when empty", async () => {
    stateBox.current = {
      ...stateBox.current,
      sessions: {},
      todos: [
        {
          id: "td_old",
          title: "红队审查投资组合目标",
          done_at: "2026-12-06T06:41:26Z",
          created_at: "2026-12-05T23:57:14Z",
          origin: "conv_hist",
          agents: [{ machine_id: "nas", session_id: "hist_worker", title: "Track 04 评审官" }],
        },
      ],
      closedCursors: { assistant: { has_more: true, next_cursor: "c1" } },
    };

    const histConv: Session = {
      machine_id: "m1",
      session_id: "conv_hist",
      title: "资产配置与年化收益目标",
      assistant: true,
      cwd: "",
      status: "idle",
      state: "idle",
      updated_at: "2026-12-06T06:41:26Z",
    };

    await act(async () => {
      root.render(
        <DerivedChatsPopover
          open
          onClose={() => {}}
          anchor={anchor}
          target={{ kind: "conversation", conversation: histConv }}
          conversations={[histConv]}
          activeKey="j:conv_hist"
        />,
      );
    });

    const dialog = document.body.querySelector<HTMLElement>("[data-derived-chats]");
    expect(dialog?.querySelector('[data-derived-tab="active"]')?.getAttribute("aria-selected")).toBe("true");
    expect(dialog?.textContent).toContain("暂无运行中的派生工作");
    expect(loadOlderClosedMock).not.toHaveBeenCalled();

    const showAll = dialog?.querySelector<HTMLButtonElement>("[data-derived-show-all]");
    expect(showAll).not.toBeNull();
    await act(async () => {
      showAll?.click();
    });
    expect(dialog?.querySelector('[data-derived-tab="all"]')?.getAttribute("aria-selected")).toBe("true");
    expect(dialog?.textContent).toContain("Track 04 评审官");
    expect(dialog?.textContent).toContain("红队审查投资组合目标");

    const emptyConv: Session = { ...histConv, session_id: "conv_empty", title: "历史新对话" };
    await act(async () => {
      root.render(
        <DerivedChatsPopover
          open
          onClose={() => {}}
          anchor={anchor}
          target={{ kind: "conversation", conversation: emptyConv }}
          conversations={[histConv, emptyConv]}
          activeKey="j:conv_empty"
        />,
      );
    });

    expect(document.body.querySelector("[data-derived-chats]")?.textContent).toContain("暂无关联的派生对话或待办");
    expect(loadOlderClosedMock).toHaveBeenCalledTimes(1);
    expect(document.body.querySelector("[data-derived-load-older]")?.textContent).toContain("加载更多历史记录");
  });
});
