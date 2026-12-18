import { render } from "preact";
import { afterEach, describe, expect, it } from "vite-plus/test";
import { userEvent } from "vite-plus/test/browser/context";
import { Switch } from "./switch.tsx";

const root = document.createElement("div");
document.body.append(root);
afterEach(() => render(null, root));

describe("Switch", () => {
  it("is a switch named by its label that toggles on click", async () => {
    render(<Switch detail="每场会议的音频保存在服务器上" label="自动录音" name="record" />, root);
    const input = root.querySelector("input");
    expect(input?.getAttribute("role")).toBe("switch");
    expect(input?.labels?.[0]?.textContent).toContain("自动录音");
    expect(input?.checked).toBe(false);
    await userEvent.click(root.querySelector("label")!);
    expect(input?.checked).toBe(true);
  });

  it("submits on with a form", () => {
    render(
      <form>
        <Switch checked label="自动录音" name="record" />
      </form>,
      root,
    );
    expect(new FormData(root.querySelector("form")!).get("record")).toBe("on");
  });
});
