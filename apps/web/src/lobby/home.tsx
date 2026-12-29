import { useState } from "preact/hooks";
import { create, createError, me, myRooms, roomFromInvite } from "../stores/room.ts";
import { Button } from "../ui/button.tsx";
import { card } from "../ui/card.tsx";
import { Dialog } from "../ui/dialog.tsx";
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

function Help() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button className={styles.help} onClick={() => setOpen(true)} type="button">
        <Icon name="help" />
        使用帮助
      </button>
      {open && (
        <Dialog
          actions={(close) => (
            <Button onClick={close} variant="primary">
              知道了
            </Button>
          )}
          onClose={() => setOpen(false)}
          title="使用帮助"
        >
          <p>收到邀请后，直接打开链接，或把链接粘贴到首页。也可以只输入链接中 /r/ 后面的部分。</p>
          <p>在预览页填写名字，检查摄像头和麦克风，再点“加入会议”。</p>
          <p>想发起会议？登录后创建会议室，再点“邀请参会”复制链接。</p>
        </Dialog>
      )}
    </>
  );
}

function Welcome() {
  return (
    <section className={styles.hero}>
      <div>
        <h1>
          一条链接，<span>就能见面。</span>
        </h1>
        <p>在浏览器里开视频会议，不用安装应用。</p>
      </div>
      <div aria-hidden="true" className={styles.faces}>
        <span>
          <Icon name="waveform" />
        </span>
        <span />
        <span>
          <Icon name="micOff" />
        </span>
        <span />
      </div>
    </section>
  );
}

function JoinRoom() {
  const [invalid, setInvalid] = useState(false);
  function onJoin(event: SubmitEvent) {
    event.preventDefault();
    const data = new FormData(event.currentTarget as HTMLFormElement);
    const name = roomFromInvite(String(data.get("invite")));
    if (name) {
      location.href = `/r/${name}`;
    } else {
      setInvalid(true);
    }
  }
  return (
    <form aria-label="加入会议" className={card} onSubmit={onJoin}>
      <div>
        <h2>
          <Icon name="link" />
          加入会议
        </h2>
        <p>{me.value ? "加入前可以检查摄像头和麦克风。" : "无需登录，加入前可以预览画面。"}</p>
      </div>
      <div className={styles.invite}>
        <input
          aria-invalid={invalid}
          aria-describedby={invalid ? "invite-error" : undefined}
          aria-label="会议链接"
          autoCapitalize="off"
          autoComplete="off"
          enterKeyHint="go"
          name="invite"
          onInput={() => setInvalid(false)}
          placeholder="粘贴会议链接"
          required
        />
        <Button type="submit" variant={me.value ? "secondary" : "primary"}>
          加入
        </Button>
      </div>
      {invalid && (
        <p id="invite-error" role="alert">
          请输入 {location.host} 的会议链接。
        </p>
      )}
    </form>
  );
}

function Host() {
  return (
    <section className={`${card} ${styles.hostAction}`}>
      <div>
        <h2>
          <Icon name="camera" />
          创建会议室
        </h2>
        <p>每次开会都能用同一条邀请链接。</p>
      </div>
      <SignedIn />
    </section>
  );
}

function CreateRoom() {
  return (
    <form className={card} onSubmit={onCreate}>
      <h2>
        <Icon name="camera" />
        新建会议室
      </h2>
      <Field label="会议名称" maxLength={100} name="title" placeholder="例如：产品周会" required />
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
  );
}

function Rooms() {
  return (
    <section aria-label="我的会议室" className={`${styles.rooms} ${card}`}>
      <h2>我的会议室</h2>
      {myRooms.value.length === 0 && <p>你创建的会议室会显示在这里。</p>}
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
  );
}

export function Home() {
  const person = me.value;
  return (
    <main className={styles.home}>
      <header>
        <div className={styles.brand}>
          <Icon name="camera" />
          Stoa
        </div>
        {person ? <SignedIn /> : <Help />}
      </header>
      {person === null && <Welcome />}
      {person && <h1>会议室</h1>}
      {person !== undefined && (
        <div className={styles.actions}>
          <div className={styles.column}>
            <JoinRoom />
            {person && <Rooms />}
          </div>
          {person ? <CreateRoom /> : <Host />}
        </div>
      )}
    </main>
  );
}
