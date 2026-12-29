package sfu

import (
	"io"
	"net"
	"strconv"
	"strings"
	"syscall"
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

func TestReceiveBufferReportsSilentCap(t *testing.T) {
	conn, err := net.ListenUDP("udp", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	}()

	// The doubled request exceeds the signed 32-bit SO_RCVBUF range
	// even on hosts with an unusually high rmem_max.
	err = growReceiveBuffer(conn, 1<<30)
	got, readErr := receiveBuffer(conn)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if err == nil || !strings.Contains(err.Error(), strconv.Itoa(got)) || !strings.Contains(err.Error(), "net.core.rmem_max") {
		t.Fatalf("buffer capped at %d bytes, want the effective size and kernel setting in the error, got %v", got, err)
	}
}

func TestMediaSocketSendBuffer(t *testing.T) {
	conn, err := net.ListenUDP("udp", nil)
	if err != nil {
		t.Fatal(err)
	}
	var socket io.Closer = conn
	defer func() {
		if err := socket.Close(); err != nil {
			t.Error(err)
		}
	}()
	size := func() int {
		t.Helper()
		n, err := socketBuffer(conn, syscall.SO_SNDBUF)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	inherited := size()
	socket = mediaConn(conn)
	got := size()
	if err := conn.SetWriteBuffer(1 << 20); err != nil {
		t.Fatal(err)
	}
	if want := max(inherited, size()); got < want {
		t.Errorf("send buffer = %d bytes, want at least %d", got, want)
	}
}

func receiveBuffer(c *net.UDPConn) (int, error) {
	return socketBuffer(c, syscall.SO_RCVBUF)
}

func growReceiveBuffer(c *net.UDPConn, bytes int) error {
	return growSocketBuffer(c, syscall.SO_RCVBUF, bytes)
}
