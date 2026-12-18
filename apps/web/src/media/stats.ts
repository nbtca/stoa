// Numbers that tell where a shared screen gets squeezed: the sender's encoder and uplink, or a
// viewer's downlink. They are read only; nothing here changes how media is sent.

/** What the browser last counted for one stream, to turn totals into rates. */
export type Counter = { bytes: number; at: number };

export type SendSample = {
  kbps: number;
  fps: number;
  width: number;
  height: number;
  /** The rate the encoder aims for; 0 when the browser does not say. */
  targetKbps: number;
  /** Why the encoder lowers quality: "none", "bandwidth", "cpu", "other" or "unknown". */
  limit: string;
  rttMs: number;
};

export type ReceiveSample = {
  kbps: number;
  fps: number;
  width: number;
  height: number;
  lost: number;
  jitterMs: number;
  framesDropped: number;
};

// The entries of an RTCStatsReport that are read here. Browsers leave out fields they do not
// support, so every one is optional.
type Stat = {
  id?: string;
  type?: string;
  kind?: string;
  nominated?: boolean;
  timestamp?: number;
  bytesSent?: number;
  bytesReceived?: number;
  framesPerSecond?: number;
  frameWidth?: number;
  frameHeight?: number;
  targetBitrate?: number;
  qualityLimitationReason?: string;
  roundTripTime?: number;
  currentRoundTripTime?: number;
  packetsLost?: number;
  jitter?: number;
  framesDropped?: number;
};

function num(value: number | undefined): number {
  return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

/** Kilobits per second since the previous call for the same key, or 0 on the first. */
function rate(counters: Map<string, Counter>, key: string, bytes: number, at: number): number {
  const before = counters.get(key);
  counters.set(key, { bytes, at });
  if (!before || at <= before.at || bytes < before.bytes) {
    return 0;
  }
  // Bytes times 8 is bits, and bits per millisecond is kilobits per second.
  return Math.round(((bytes - before.bytes) * 8) / (at - before.at));
}

/** Summarizes the video stream of one sender, as from `sender.getStats()`. */
export function sendSample(
  report: RTCStatsReport,
  counters: Map<string, Counter>,
): SendSample | undefined {
  let sample: Omit<SendSample, "rttMs"> | undefined;
  let rttMs = 0;
  report.forEach((entry: Stat) => {
    if (entry.type === "outbound-rtp" && entry.kind === "video") {
      sample = {
        kbps: rate(counters, entry.id ?? "", num(entry.bytesSent), num(entry.timestamp)),
        fps: num(entry.framesPerSecond),
        width: num(entry.frameWidth),
        height: num(entry.frameHeight),
        targetKbps: Math.round(num(entry.targetBitrate) / 1000),
        limit: entry.qualityLimitationReason ?? "unknown",
      };
    } else if (entry.type === "remote-inbound-rtp" && entry.kind === "video") {
      rttMs = Math.round(num(entry.roundTripTime) * 1000);
    } else if (entry.type === "candidate-pair" && entry.nominated === true && rttMs === 0) {
      rttMs = Math.round(num(entry.currentRoundTripTime) * 1000);
    }
  });
  return sample && { ...sample, rttMs };
}

/** Summarizes every received video stream, as from `peerConnection.getStats()`. */
export function receiveSamples(
  report: RTCStatsReport,
  counters: Map<string, Counter>,
): Array<ReceiveSample> {
  const samples: Array<ReceiveSample> = [];
  report.forEach((entry: Stat) => {
    if (entry.type !== "inbound-rtp" || entry.kind !== "video") {
      return;
    }
    samples.push({
      kbps: rate(counters, entry.id ?? "", num(entry.bytesReceived), num(entry.timestamp)),
      fps: num(entry.framesPerSecond),
      width: num(entry.frameWidth),
      height: num(entry.frameHeight),
      lost: num(entry.packetsLost),
      jitterMs: Math.round(num(entry.jitter) * 1000),
      framesDropped: num(entry.framesDropped),
    });
  });
  return samples;
}
