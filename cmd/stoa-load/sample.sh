#!/bin/sh
# Run on each Linux host once stoa-load prints "measuring". For a 30 s run:
#   sh sample.sh "$pid" eth0 20
# CPU and RSS belong to the process. Traffic covers the interface, and UDP
# errors cover its network namespace. Use an isolated host or container.
set -eu
export LC_ALL=C

if [ "$#" -ne 3 ] || ! [ "$1" -gt 0 ] || ! [ "$3" -gt 0 ]; then
    echo "Usage: sh sample.sh PID INTERFACE SECONDS" >&2
    exit 1
fi
pid=$1
iface=$2
hz=$(getconf CLK_TCK)
if [ ! "/proc/$pid/ns/net" -ef /proc/self/ns/net ]; then
    echo "Run sample.sh in the same network namespace as PID $pid." >&2
    exit 1
fi

snapshot() {
    awk '
        FILENAME == "/proc/uptime" { t = $1 }
        FILENAME ~ /\/stat$/ {
            # The parenthesized process name can contain spaces.
            sub(/^.*\) /, "")
            ticks = $12 + $13
            start = $20
        }
        /^VmRSS:/ { rss = $2 }
        /^(Udp: [0-9])/ { rcv = $6; snd = $7 }
        FILENAME ~ /\/rx_bytes$/ { rx = $1 }
        FILENAME ~ /\/tx_bytes$/ { tx = $1 }
        END {
            if (!t || !start || rss == "" || rcv == "" || snd == "" || rx == "" || tx == "") exit 1
            print t, start, ticks, rss, rx, tx, rcv, snd
        }
    ' /proc/uptime "/proc/$pid/stat" "/proc/$pid/status" /proc/net/snmp \
        "/sys/class/net/$iface/statistics/rx_bytes" "/sys/class/net/$iface/statistics/tx_bytes"
}

before=$(snapshot)
sleep "$3"
after=$(snapshot)
printf '%s\n' "$before" "$after" | awk -v hz="$hz" '
    NR == 1 { split($0, prev); next }
    {
        seconds = $1 - prev[1]
        if (seconds <= 0 || $2 != prev[2] || $3 < prev[3] ||
            $5 < prev[5] || $6 < prev[6] || $7 < prev[7] || $8 < prev[8]) {
            print "The process changed or a counter reset during sampling." > "/dev/stderr"
            exit 1
        }
        printf "%.2f s, CPU %.2f%% of one core, RSS %.2f MiB\n", seconds, ($3-prev[3])*100/hz/seconds, $4/1024
        printf "interface RX %.2f Mbit/s, TX %.2f Mbit/s\n", ($5-prev[5])*8e-6/seconds, ($6-prev[6])*8e-6/seconds
        printf "UDP RcvbufErrors %d, SndbufErrors %d\n", $7-prev[7], $8-prev[8]
    }
'
