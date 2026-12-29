import { useEffect } from "preact/hooks";
import { type RecordedMeeting, recordingURL, type RoomInfo } from "../api.ts";
import { useTitle } from "../app/title.ts";
import { ask } from "../stores/confirm.ts";
import { chooseSpeaker, speaker } from "../stores/devices.ts";
import {
  choosePreviewDevice,
  endedReason,
  join,
  joinError,
  openPreview,
  preview,
  previewNotice,
  setWant,
  wantCamera,
  wantMic,
} from "../stores/meeting.ts";
import {
  currentRoom,
  me,
  ownerError,
  removeRecording as deleteRecordingNow,
  roomRecordings,
  toggleRecord,
} from "../stores/room.ts";
import { Avatar } from "../ui/avatar.tsx";
import { Button, ButtonLink } from "../ui/button.tsx";
import { card } from "../ui/card.tsx";
import { Control } from "../ui/control.tsx";
import { Field } from "../ui/field.tsx";
import { Switch } from "../ui/switch.tsx";
import { DeviceSelect } from "../views/device-select.tsx";
import { InviteButton } from "../views/invite.tsx";
import { Tile } from "../views/tile.tsx";
import { SignedIn } from "./account.tsx";
import styles from "./lobby.module.css";

function onJoin(event: SubmitEvent) {
  event.preventDefault();
  const room = currentRoom.value;
  if (!room) {
    return;
  }
  const data = new FormData(event.currentTarget as HTMLFormElement);
  const name = me.value?.name ?? String(data.get("name")).trim();
  void join(room.name, name);
}

function Preview() {
  useEffect(() => {
    void openPreview();
  }, []);
  const stream = preview.value;
  const camera = wantCamera.value;
  const hasMic = (stream?.getAudioTracks().length ?? 0) > 0;
  const hasCamera = (stream?.getVideoTracks().length ?? 0) > 0;
  const mic = stream?.getAudioTracks()[0]?.getSettings().deviceId ?? "";
  const cam = stream?.getVideoTracks()[0]?.getSettings().deviceId ?? "";
  return (
    <section aria-label="会前检查" className={`preview ${styles.preview}`}>
      <div className={styles.previewStage}>
        <Tile
          cameraOff={!camera}
          hand={false}
          label={me.value?.name ?? "我"}
          micOff={!wantMic.value}
          mirror
          muted
          stream={stream}
        />
        {stream === null && !previewNotice.value && (
          <p className={styles.previewWait} role="status">
            正在打开摄像头和麦克风……
          </p>
        )}
        <div className={styles.previewControls}>
          <Control
            disabled={!hasMic}
            icon={wantMic.value && hasMic ? "mic" : "micOff"}
            off={!wantMic.value || !hasMic}
            onClick={() => setWant("audio", !wantMic.value)}
            pressed={hasMic && !wantMic.value}
          >
            {wantMic.value && hasMic ? "关麦克风" : "开麦克风"}
          </Control>
          <Control
            disabled={!hasCamera}
            icon={camera && hasCamera ? "camera" : "cameraOff"}
            off={!camera || !hasCamera}
            onClick={() => setWant("video", !camera)}
            pressed={hasCamera && !camera}
          >
            {camera && hasCamera ? "关摄像头" : "开摄像头"}
          </Control>
        </div>
      </div>
      <div className={styles.previewDevices}>
        {hasMic && (
          <DeviceSelect
            kind="audioinput"
            label="麦克风"
            onChange={(id) => void choosePreviewDevice("audioinput", id)}
            value={mic}
          />
        )}
        {hasCamera && (
          <DeviceSelect
            kind="videoinput"
            label="摄像头"
            onChange={(id) => void choosePreviewDevice("videoinput", id)}
            value={cam}
          />
        )}
        {"setSinkId" in HTMLMediaElement.prototype && (
          <DeviceSelect
            kind="audiooutput"
            label="扬声器"
            onChange={chooseSpeaker}
            value={speaker.value || "default"}
          />
        )}
      </div>
      {previewNotice.value && <p role="status">{previewNotice.value}</p>}
      {hasMic && wantMic.value && (
        <p className={styles.hint}>说句话，画面边缘亮起绿光说明麦克风正常</p>
      )}
    </section>
  );
}

export function RoomLobby() {
  const room = currentRoom.value;
  useTitle(room ? `${room.title} · Stoa` : "Stoa");
  if (room === undefined) {
    return null;
  }
  if (room === null) {
    return (
      <main className={styles.lobby}>
        <div className={`${styles.empty} ${card}`}>
          <h1>这个会议室不存在</h1>
          <p className="meta">请检查链接是否完整，或者联系发起会议的人。</p>
          <ButtonLink href="/">返回首页</ButtonLink>
        </div>
      </main>
    );
  }
  const person = me.value;
  return (
    <main className={`${styles.lobby} ${styles.room}`}>
      <div className={styles.join}>
        <Preview />
        <div className={styles.joinSide}>
          <div className={styles.heading}>
            <h1>{room.title}</h1>
            <div className={styles.host}>
              <p className="meta">由 {room.ownerName} 发起</p>
              <InviteButton title={room.title} />
            </div>
          </div>
          {room.record && (
            <p className={styles.recordingNote}>
              <span className="rec-dot" />
              这个会议室会录音，加入后你的声音会被录下并保存在服务器上
            </p>
          )}
          {endedReason.value && <p role="alert">{endedReason.value}</p>}
          <form className={card} onSubmit={onJoin}>
            {person ? (
              <p className={styles.as}>
                <Avatar name={person.name} />
                将以 {person.name} 的身份加入
              </p>
            ) : (
              <Field autoComplete="name" label="你的名字" maxLength={64} name="name" required />
            )}
            <Button large type="submit" variant="primary">
              加入会议
            </Button>
            {joinError.value && <p role="alert">{joinError.value}</p>}
          </form>
          <SignedIn />
        </div>
      </div>
      {room.mine && <OwnerPanel room={room} />}
    </main>
  );
}

function removeRecording(room: RoomInfo, meeting: RecordedMeeting) {
  ask({
    title: "删除这场会议的全部录音？",
    detail: "删除后无法恢复。",
    action: "删除",
    run: () => deleteRecordingNow(room, meeting),
  });
}

const dateTime = new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "short" });

const sizeUnits = (["kilobyte", "megabyte", "gigabyte"] as const).map(
  (unit) => new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1, style: "unit", unit }),
);

function fileSize(bytes: number): string {
  const exponent = Math.min(Math.max(Math.floor(Math.log10(bytes) / 3), 1), 3);
  return sizeUnits[exponent - 1]?.format(bytes / 1000 ** exponent) ?? "";
}

function OwnerPanel({ room }: { room: RoomInfo }) {
  return (
    <section aria-label="会议室设置" className={`${styles.owner} ${card}`}>
      <h2>会议室设置</h2>
      <Switch
        checked={room.record}
        detail="修改从下一场会议开始生效"
        label="自动录音"
        onChange={() => toggleRecord(room)}
      />
      {ownerError.value && <p role="alert">{ownerError.value}</p>}
      <h2>录音</h2>
      {roomRecordings.value.length === 0 ? (
        <p className={styles.hint}>还没有录音。</p>
      ) : (
        <ul className={`recordings ${styles.recordings}`}>
          {roomRecordings.value.map((m) => (
            <li key={m.id}>
              <div className={styles.meetingHead}>
                <span>{dateTime.format(new Date(m.start))}</span>
                <Button onClick={() => removeRecording(room, m)} variant="danger-link">
                  删除
                </Button>
              </div>
              <ul>
                {m.files.map((f) => (
                  <li key={f.name}>
                    <a download href={recordingURL(room.name, m.id, f.name)}>
                      {f.person}
                      {f.source === "screen-audio" ? " 的屏幕声音" : ""}
                    </a>
                    <span>{fileSize(f.size)}</span>
                  </li>
                ))}
              </ul>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
