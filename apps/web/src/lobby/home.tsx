import { create, createError, me, myRooms } from "../stores/room.ts";
import { Button } from "../ui/button.tsx";
import { card } from "../ui/card.tsx";
import { Field } from "../ui/field.tsx";
import { Icon } from "../ui/icon.tsx";
import { Switch } from "../ui/switch.tsx";
import { SignedIn } from "./account.tsx";
import styles from "./lobby.module.css";

function onCreate(event: SubmitEvent) {
  event.preventDefault();
  const data = new FormData(event.currentTarget as HTMLFormElement);
  create(String(data.get("name")), String(data.get("title")).trim(), data.get("record") === "on");
}

export function Home() {
  const person = me.value;
  return (
    <main className={`${styles.lobby} ${styles.home}`}>
      <header className={styles.hero}>
        <h1 className={styles.brand}>Stoa</h1>
        <p className={styles.tagline}>
          在浏览器里开视频会议。参会的人打开链接就能加入，不用装任何软件。
        </p>
        <SignedIn />
      </header>
      {person === null && (
        <p className={`${card} meta`}>
          登录后可以创建会议室。参加别人的会议只需打开对方发来的链接。
        </p>
      )}
      {person && (
        <>
          <form className={card} onSubmit={onCreate}>
            <h2>新建会议室</h2>
            <Field
              label="会议名称"
              maxLength={100}
              name="title"
              placeholder="例如：产品周会"
              required
            />
            <Field
              autoComplete="off"
              label="会议室地址"
              name="name"
              pattern="[a-z0-9][a-z0-9\-]{0,62}"
              placeholder="weekly"
              prefix={`${location.host}/r/`}
              required
              title="小写字母、数字或连字符"
            />
            <Switch detail="每场会议的音频保存在服务器上" label="自动录音" name="record" />
            <Button large type="submit" variant="primary">
              创建会议室
            </Button>
            {createError.value && <p role="alert">{createError.value}</p>}
          </form>
          {myRooms.value.length > 0 && (
            <section aria-label="我的会议室" className={`${styles.rooms} ${card}`}>
              <h2>我的会议室</h2>
              <ul>
                {myRooms.value.map((r) => (
                  <li key={r.name}>
                    <a href={`/r/${r.name}`}>
                      <span className={styles.title}>{r.title}</span>
                      <span className="meta">
                        /r/{r.name}
                        {r.record && <span className={styles.tag}>录音</span>}
                      </span>
                      <Icon name="chevronRight" />
                    </a>
                  </li>
                ))}
              </ul>
            </section>
          )}
        </>
      )}
    </main>
  );
}
