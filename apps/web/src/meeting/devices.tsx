import { useRef } from "preact/hooks";
import type { Session } from "../media/session.ts";
import { chooseInput, chooseSpeaker, loadDevices, speaker } from "../stores/devices.ts";
import { devicesOpen, setDevicesOpen } from "../stores/panels.ts";
import { Control } from "../ui/control.tsx";
import { useDismiss } from "../ui/dismiss.ts";
import { DeviceSelect } from "../views/device-select.tsx";

function Devices({ current }: { current: Session }) {
  const stream = current.local.value;
  const mic = stream?.getAudioTracks()[0]?.getSettings().deviceId ?? "";
  const camera = stream?.getVideoTracks()[0]?.getSettings().deviceId ?? "";
  return (
    <section aria-label="设备" className="devices">
      <h2>设备</h2>
      {mic && (
        <DeviceSelect
          kind="audioinput"
          label="麦克风"
          onChange={(id) => chooseInput(current, "audioinput", id)}
          value={mic}
        />
      )}
      {camera && (
        <DeviceSelect
          kind="videoinput"
          label="摄像头"
          onChange={(id) => chooseInput(current, "videoinput", id)}
          value={camera}
        />
      )}
      {"setSinkId" in HTMLMediaElement.prototype && (
        <DeviceSelect
          kind="audiooutput"
          label="扬声器"
          onChange={chooseSpeaker}
          // The empty ID is the system default, which Chromium also lists as "default".
          value={speaker.value || "default"}
        />
      )}
    </section>
  );
}

export function DevicesControl({ current }: { current: Session }) {
  const root = useRef<HTMLDivElement>(null);
  useDismiss(devicesOpen, closeDevices, root);
  return (
    <div className="anchor" ref={root}>
      <Control
        icon="settings"
        onClick={() => {
          setDevicesOpen(!devicesOpen.value);
          if (devicesOpen.value) {
            void loadDevices();
          }
        }}
        pressed={devicesOpen.value}
      >
        设备
      </Control>
      {devicesOpen.value && <Devices current={current} />}
    </div>
  );
}

const closeDevices = () => setDevicesOpen(false);
