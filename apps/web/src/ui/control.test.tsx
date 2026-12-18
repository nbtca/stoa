import { render } from "preact";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { userEvent } from "vite-plus/test/browser/context";
import { Control } from "./control.tsx";

const root = document.createElement("div");
document.body.append(root);
afterEach(() => render(null, root));

describe("Control", () => {
  it("is a toggle button named by its children, with the tooltip hidden from screen readers", async () => {
    const onClick = vi.fn();
    render(
      <Control icon="mic" onClick={onClick} pressed={false} shortcut="M">
        关麦克风
      </Control>,
      root,
    );
    const button = root.querySelector("button")!;
    expect(button.getAttribute("aria-pressed")).toBe("false");
    expect(button.querySelector(".visually-hidden")?.textContent).toBe("关麦克风");
    expect(button.querySelector(".control-tip")?.getAttribute("aria-hidden")).toBe("true");
    await userEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("shows its tooltip after hovering", async () => {
    render(
      <Control hint="参会者" icon="people" onClick={() => undefined}>
        4 人
      </Control>,
      root,
    );
    const tip = root.querySelector<HTMLElement>(".control-tip")!;
    expect(getComputedStyle(tip).opacity).toBe("0");
    await userEvent.hover(root.querySelector("button")!);
    await expect.poll(() => getComputedStyle(tip).opacity, { timeout: 2000 }).toBe("1");
    expect(tip.textContent).toBe("参会者");
  });
});
