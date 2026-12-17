// Opus parameters for the answer to a publisher offer. A browser encodes Opus the way the
// remote description asks, and pion copies the offer's parameters into its answer, so the
// server cannot ask: the client adds them to the answer it receives.
//
// usedtx: Chrome sends about one packet per 400 ms of silence instead of 50 a second.
// maxaveragebitrate: the encoder's target. Browsers default to about 32 kbit/s, which is
// fine for speech and thin for the sound of a shared screen.
const microphoneBitrate = 64_000;
const screenAudioBitrate = 96_000;

/** Returns sdp with these parameters set on every Opus codec; screenMids are the mids of the screen sound. */
export function withOpusParams(sdp: string, screenMids: ReadonlySet<string> = new Set()): string {
  return sdp
    .split(/(?=^m=)/m)
    .map((section) => {
      if (!section.startsWith("m=audio")) {
        return section;
      }
      const opus = /^a=rtpmap:(\d+) opus\/48000/im.exec(section)?.[1];
      if (!opus) {
        return section;
      }
      const mid = /^a=mid:(\S+)/m.exec(section)?.[1];
      const bitrate =
        mid !== undefined && screenMids.has(mid) ? screenAudioBitrate : microphoneBitrate;
      const want = { usedtx: "1", maxaveragebitrate: String(bitrate) };
      const fmtp = new RegExp(`^a=fmtp:${opus} (.*)$`, "m");
      if (fmtp.test(section)) {
        return section.replace(
          fmtp,
          (_, existing: string) => `a=fmtp:${opus} ${merge(existing, want)}`,
        );
      }
      return section.replace(
        new RegExp(`^a=rtpmap:${opus} .*$`, "m"),
        (rtpmap) => `${rtpmap}\r\na=fmtp:${opus} ${merge("", want)}`,
      );
    })
    .join("");
}

// merge sets want on a list of fmtp parameters, keeping the others and their order.
function merge(existing: string, want: Record<string, string>): string {
  const params = new Map<string, string | undefined>();
  for (const part of existing.split(";")) {
    const [key, ...value] = part.trim().split("=");
    if (key) {
      params.set(key, value.length > 0 ? value.join("=") : undefined);
    }
  }
  for (const [key, value] of Object.entries(want)) {
    params.set(key, value);
  }
  return [...params]
    .map(([key, value]) => (value === undefined ? key : `${key}=${value}`))
    .join(";");
}
