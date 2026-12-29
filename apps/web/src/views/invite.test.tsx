import { render } from "preact";
import { afterEach, expect, it, vi } from "vite-plus/test";
import { userEvent } from "vite-plus/test/browser/context";
import { InviteButton } from "./invite.tsx";

const root = document.createElement("div");
document.body.append(root);
const address = location.href;

afterEach(() => {
  render(null, root);
  history.replaceState(null, "", address);
  vi.restoreAllMocks();
});

async function openInvite() {
  history.replaceState(null, "", "/r/team?stats#private");
  render(<InviteButton title="周会" />, root);
  const button = root.querySelector("button")!;
  await userEvent.click(button);
  await expect.poll(() => root.querySelector("dialog")?.open).toBe(true);
  const dialog = root.querySelector("dialog")!;
  const text = dialog.querySelector("textarea")!;
  const copy = [...dialog.querySelectorAll("button")].find((b) => b.textContent === "复制邀请")!;
  return { button, copy, text };
}

it("shows the title and room link without the query or fragment, then restores focus", async () => {
  const { button, text } = await openInvite();
  expect(text.readOnly).toBe(true);
  expect(text.value).toBe(`邀请你参加「周会」\n${location.origin}/r/team`);
  await userEvent.keyboard("{Escape}");
  await expect.poll(() => root.querySelector("dialog")).toBeNull();
  expect(document.activeElement).toBe(button);
});

it("selects the invitation for manual copying when the clipboard denies access", async () => {
  vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(
    new DOMException("", "NotAllowedError"),
  );
  const { copy, text } = await openInvite();
  await userEvent.click(copy);
  await expect.poll(() => root.querySelector('[role="alert"]')?.textContent).toContain("手动复制");
  expect(document.activeElement).toBe(text);
  expect(text.selectionStart).toBe(0);
  expect(text.selectionEnd).toBe(text.value.length);
});
