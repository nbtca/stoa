import { render } from "preact";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { userEvent } from "vite-plus/test/browser/context";
import { ConfirmDialog } from "./dialog.tsx";

const root = document.createElement("div");
document.body.append(root);
afterEach(() => render(null, root));

async function open() {
  const onClose = vi.fn();
  const onConfirm = vi.fn();
  render(
    <ConfirmDialog
      action="移出"
      detail="对方会立即离开。"
      onClose={onClose}
      onConfirm={onConfirm}
      title="将 Bob 移出会议？"
    />,
    root,
  );
  const dialog = root.querySelector("dialog");
  if (!dialog) {
    throw new Error("no dialog");
  }
  // Preact runs effects, which open the dialog, after the next frame.
  await expect.poll(() => dialog.open).toBe(true);
  return { dialog, onClose, onConfirm };
}

describe("ConfirmDialog", () => {
  it("opens modal with focus on cancel, named by its title", async () => {
    const { dialog } = await open();
    expect(dialog.open).toBe(true);
    expect(dialog.matches(":modal")).toBe(true);
    expect(document.activeElement?.textContent).toBe("取消");
    expect(document.getElementById(dialog.getAttribute("aria-labelledby") ?? "")?.textContent).toBe(
      "将 Bob 移出会议？",
    );
  });

  it("runs the action once and closes", async () => {
    const { dialog, onClose, onConfirm } = await open();
    const confirm = [...dialog.querySelectorAll("button")].find((b) => b.textContent === "移出");
    await userEvent.click(confirm!);
    expect(onConfirm).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(dialog.open).toBe(false);
  });

  it("closes without the action on Escape", async () => {
    const { dialog, onClose, onConfirm } = await open();
    await userEvent.keyboard("{Escape}");
    expect(dialog.open).toBe(false);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onConfirm).not.toHaveBeenCalled();
  });
});
