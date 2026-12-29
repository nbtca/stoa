package sfu

import (
	"io"
	"net"
	"testing"
)

func TestMediaSocketReceiveBuffer(t *testing.T) {
	closeConn := func(c io.Closer) {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}
	srv, err := NewServer(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn(srv)

	// Ask the kernel for a reference size because rmem_max can cap the request.
	ref, err := net.ListenUDP("udp", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn(ref)
	size := func(conn *net.UDPConn) int {
		t.Helper()
		// File.Fd would switch the live ICE socket to blocking mode.
		n, err := receiveBuffer(conn)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	inherited := size(ref)
	if err := ref.SetReadBuffer(1 << 20); err != nil {
		t.Fatal(err)
	}
	if got, want := size(srv.udp.(*net.UDPConn)), max(inherited, size(ref)); got < want {
		t.Errorf("media socket receive buffer = %d bytes, want at least %d", got, want)
	}
	before := size(ref)
	if err := growReceiveBuffer(ref, 4096); err != nil {
		t.Fatal(err)
	}
	if got := size(ref); got < before {
		t.Errorf("receive buffer shrank from %d to %d bytes", before, got)
	}
}
