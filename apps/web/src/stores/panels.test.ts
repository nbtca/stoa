import { describe, expect, it } from "vite-plus/test";
import {
  chatOpen,
  countUnread,
  peopleOpen,
  pinned,
  resetPanels,
  toggleChat,
  togglePeople,
  togglePin,
  unread,
} from "./panels.ts";

describe("panels", () => {
  it("opens chat or the participant list, never both", () => {
    resetPanels();
    toggleChat();
    expect([chatOpen.value, peopleOpen.value]).toEqual([true, false]);
    togglePeople();
    expect([chatOpen.value, peopleOpen.value]).toEqual([false, true]);
    toggleChat();
    expect([chatOpen.value, peopleOpen.value]).toEqual([true, false]);
  });

  it("counts messages only while chat is closed, and clears them on opening it", () => {
    resetPanels();
    countUnread();
    countUnread();
    expect(unread.value).toBe(2);
    toggleChat();
    expect(unread.value).toBe(0);
    countUnread();
    expect(unread.value).toBe(0);
  });

  it("unpins a tile when it is pinned again", () => {
    togglePin("a");
    expect(pinned.value).toBe("a");
    togglePin("b");
    expect(pinned.value).toBe("b");
    togglePin("b");
    expect(pinned.value).toBeNull();
  });
});
