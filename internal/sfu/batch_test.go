package sfu

import (
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"testing"
	"time"
)

// Packets queued for several receivers must all arrive intact and in order, also when
// one destination cannot be sent to.
func TestBatchConnDeliversEveryPacket(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the batch sender runs only on Linux")
	}
	udp, err := net.ListenUDP("udp", &net.UDPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	b := newBatchConn(udp)
	defer func() { _ = b.Close() }()

	const receivers, perReceiver = 3, 200
	var conns []*net.UDPConn
	for range receivers {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		conns = append(conns, c)
	}
	// Port 0 is refused by the kernel, so its send fails inside a batch.
	unreachable := netip.MustParseAddrPort("127.0.0.1:0")
	for i := range perReceiver {
		for r, c := range conns {
			p := fmt.Appendf(nil, "%d-%d", r, i)
			if _, err := b.WriteToAddrPort(p, c.LocalAddr().(*net.UDPAddr).AddrPort()); err != nil {
				t.Fatal(err)
			}
		}
		if i%50 == 0 {
			_, _ = b.WriteToAddrPort([]byte("lost"), unreachable)
		}
	}

	buf := make([]byte, 64)
	for r, c := range conns {
		if err := c.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		for i := range perReceiver {
			n, err := c.Read(buf)
			if err != nil {
				t.Fatalf("receiver %d got %d of %d packets: %v", r, i, perReceiver, err)
			}
			if got, want := string(buf[:n]), fmt.Sprintf("%d-%d", r, i); got != want {
				t.Fatalf("receiver %d packet %d is %q, want %q", r, i, got, want)
			}
		}
	}
}
