import { useCallback, useEffect, useRef } from "preact/hooks";
import type { ChatMessage, Session } from "../media/session.ts";
import { toggleChat } from "../stores/panels.ts";
import { IconButton } from "../ui/button.tsx";
import { Icon } from "../ui/icon.tsx";
import styles from "./chat.module.css";
import panel from "./panel.module.css";

function ChatEntry({ message, follows }: { message: ChatMessage; follows: boolean }) {
  return (
    <li
      className={[message.mine && styles.mine, follows && styles.follows].filter(Boolean).join(" ")}
    >
      {!follows && <span className={styles.from}>{message.mine ? "我" : message.name}</span>}
      <p>{message.text}</p>
    </li>
  );
}

export function Chat({ current }: { current: Session }) {
  const list = useRef<HTMLOListElement>(null);
  const messages = current.chat.value;
  useEffect(() => {
    list.current?.lastElementChild?.scrollIntoView({ block: "end" });
  }, [messages]);
  const send = useCallback(
    (event: SubmitEvent) => {
      event.preventDefault();
      const form = event.currentTarget as HTMLFormElement;
      const input = form.elements.namedItem("text") as HTMLInputElement;
      const text = input.value.trim();
      if (text) {
        current.sendChat(text);
        form.reset();
      }
    },
    [current],
  );
  return (
    <aside aria-label="聊天" className={`chat ${panel.panel} ${styles.chat}`}>
      <header>
        <h2>聊天</h2>
        <IconButton label="关闭聊天" onClick={toggleChat}>
          <Icon name="close" />
        </IconButton>
      </header>
      <ol ref={list}>
        {messages.length === 0 && (
          <li className={styles.empty}>还没有消息。消息只发给这场会议里的人。</li>
        )}
        {messages.map((message, i) => (
          <ChatEntry
            follows={messages[i - 1]?.from === message.from}
            key={message.seq}
            message={message}
          />
        ))}
      </ol>
      <form onSubmit={send}>
        <input
          aria-label="聊天消息"
          autoComplete="off"
          disabled={current.state.value !== "joined"}
          maxLength={2000}
          name="text"
          placeholder="发送消息"
        />
        <button aria-label="发送" className={styles.send} type="submit">
          <Icon name="send" />
        </button>
      </form>
    </aside>
  );
}
