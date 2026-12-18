import { devices } from "../stores/devices.ts";
import type { IconName } from "../ui/icon.tsx";
import { Select } from "../ui/select.tsx";

const deviceIcons: Record<MediaDeviceKind, IconName> = {
  audioinput: "mic",
  audiooutput: "speaker",
  videoinput: "camera",
};

export function DeviceSelect({
  kind,
  label,
  onChange,
  value,
}: {
  kind: MediaDeviceKind;
  label: string;
  onChange: (id: string) => void;
  value: string;
}) {
  const options = devices.value.filter((d) => d.kind === kind);
  if (options.length === 0) {
    return null;
  }
  return (
    <Select
      icon={deviceIcons[kind]}
      label={label}
      onChange={onChange}
      options={options.map((d, i) => ({
        value: d.deviceId,
        label: d.label || `${label} ${i + 1}`,
      }))}
      value={value}
    />
  );
}
