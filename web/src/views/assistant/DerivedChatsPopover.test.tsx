// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DerivedChatsPopover } from "./DerivedChatsPopover";
import type { Session } from "../../lib/types";

vi.mock("../../lib/store", () => ({
  useStore: (sel: (s: Record<string, unknown>) => unknown) =>
    sel({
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
    }),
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
    expect(dialog?.textContent).toContain("工作中");
    expect(dialog?.textContent).toContain("查看关联待办");

    const tabs = dialog?.querySelector<HTMLElement>("[data-derived-filter-tabs]");
    expect(tabs?.className).toContain("overflow-x-auto");
    expect(tabs?.className).toContain("min-w-0");
  });
});
