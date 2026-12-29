# Measure a meeting

Use two Linux hosts on an isolated network. The test server admits anyone and exposes profiling endpoints without authentication. `-http` binds signaling and diagnostics to the test address. Media still listens on all interfaces. Keep the test ports off the public network.

Build the tool on both hosts from the same checkout, or copy the binary to a matching architecture.

```sh
go build -trimpath -o bin/stoa-load ./cmd/stoa-load
```

Set `SERVER_IP` to the server's private IPv4 address on both hosts. On the server, start the SFU.

```sh
bin/stoa-load -serve -http "$SERVER_IP:18180" &
server=$!
```

On the other host, start the participants.

```sh
bin/stoa-load -http "$SERVER_IP:18180" -peers 15 -layer high -duration 30s &
load=$!
```

When the generator prints `measuring`, start sampling on both hosts. Replace `eth0` with the test interface. Keep both samples inside the measurement interval.

On the server, run

```sh
sh cmd/stoa-load/sample.sh "$server" eth0 20
```

On the load generator, run

```sh
sh cmd/stoa-load/sample.sh "$load" eth0 20
wait "$load"
```

After the generator exits, stop the test server with `kill "$server"`. For a comparison, run Galene 1.2.2 on the same server with `-insecure -http "$SERVER_IP:18180" -turn=`. Configure the test group `load` to let anyone with the password `load` present. Pass `-galene` to the generator.

## Read the results

- Use the server's interface TX rate for egress. The generator counts received RTP bytes, which exclude transport overhead and packets that never arrived.
- CPU is a percentage of one core over the sample. RSS is the process's resident memory at the end. Interface and UDP counters include other traffic in the same network namespace.
- Check UDP buffer errors on both hosts. A receiver can run out of buffer space even when the server has CPU to spare. In the server's `UDP send queue full` log, `total` counts drops before packets reached the kernel and `audio` counts the Opus packets among them. Both include warmup.
- Check the requested layer against the per-publisher rates at `load-0`. Audio and video gaps only appear when another packet arrives. A late packet within the 64-packet replay window can fill a gap from the warmup and reduce the count.
- The stall count includes each visible video track once if it receives no packets in a full one-second sample. With `-visible 8` and at least nine participants, expect eight visible cameras per viewer, plus any shared screen.

For a paged grid use `-layer low -visible 8`. Add `-screen` on Stoa to send one shared screen to all other participants. These runs publish both camera layers and continuous synthetic audio.

## Check subscriber feedback

Stoa logs the following fields when a participant leaves. They cover the whole session, including warmup. A value of `-1` means the server received no usable sample.

- `video_rr_rtt_ms` is the mean round-trip time from video receiver reports. The separate `rtt_ms` field comes from ICE and may describe the publishing connection.
- `video_rr_loss_pct` estimates video loss by weighting each report's loss fraction by the number of sequence numbers since the preceding report. This can differ from the generator's net gaps when packets arrive late or a report goes missing.
- `remb_kbps` is the subscriber's latest receiver-estimated maximum bitrate. A report can cover several videos. Count its bitrate once. The synthetic client sends receiver reports but does not send REMB. Its layer requests stay fixed, so use a browser to test adaptation.

When video loss or rising RTT indicates congestion, Stoa uses a recent REMB estimate to reduce camera traffic for that viewer. It keeps the screen share and gives pinned cameras and speakers priority. After four healthy reporting intervals, the server tries one more layer. Hidden cameras stay paused.

## Measure recording storage

```sh
go test ./internal/record -run '^$' -bench '^BenchmarkTrackStorage$' -benchtime=1x
```

Each case writes one hour of synthetic audio timestamps through the Ogg writer. The reported bytes per audio second measure file growth. They exclude room metadata, filesystem overhead and the cost of running the server. Real Opus rates vary with speech and silence.
