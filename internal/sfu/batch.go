package sfu

import (
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"runtime"
	"sync"
	"syscall"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// In a 50-person room one round of audio and video reports can coincide
// with 50 × 49 audio packets. Let the queue absorb that burst without
// increasing the number of packets per sendmmsg call.
const (
	batchSize  = 64
	queueLimit = 8192
)

// mediaConn returns the socket the ICE UDP mux uses. Only Linux has sendmmsg, and only
// there does a dual-stack socket accept the IPv4 addresses x/net writes for it.
func mediaConn(c *net.UDPConn) net.PacketConn {
	if runtime.GOOS != "linux" {
		return c
	}
	// All peers share one socket. Keyframes and RTCP reports can arrive in
	// bursts, and one incoming packet can trigger many outgoing writes.
	if err := growSocketBuffer(c, syscall.SO_RCVBUF, 4<<20); err != nil {
		slog.Warn("could not set the requested UDP receive buffer size", "err", err)
	}
	if err := growSocketBuffer(c, syscall.SO_SNDBUF, 1<<20); err != nil {
		slog.Warn("could not set the requested UDP send buffer size", "err", err)
	}
	return newBatchConn(c)
}

func socketBuffer(c *net.UDPConn, option int) (int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var size int
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		size, sockErr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, option)
	}); err != nil {
		return 0, err
	}
	return size, sockErr
}

func growSocketBuffer(c *net.UDPConn, option, bytes int) error {
	size, err := socketBuffer(c, option)
	// Linux doubles buffer requests. Preserve larger host defaults.
	target := 2 * int64(bytes)
	if err != nil || int64(size) >= target {
		return err
	}
	set, name, limit := c.SetReadBuffer, "SO_RCVBUF", "net.core.rmem_max"
	if option == syscall.SO_SNDBUF {
		set, name, limit = c.SetWriteBuffer, "SO_SNDBUF", "net.core.wmem_max"
	}
	if err := set(bytes); err != nil {
		return err
	}
	size, err = socketBuffer(c, option)
	if err != nil {
		return err
	}
	if int64(size) < target {
		return fmt.Errorf("kernel capped %s at %d bytes, want %d (check %s)", name, size, target, limit)
	}
	return nil
}

// batchConn sends UDP packets in batches, one sendmmsg call for all packets queued while
// the previous call ran, instead of one sendto per packet. Under light load each batch
// holds one packet, so nothing waits on a timer. Reads go straight to the socket.
type batchConn struct {
	*net.UDPConn
	batch interface {
		WriteBatch([]ipv4.Message, int) (int, error)
	}

	mu    sync.Mutex
	queue []queuedPacket
	ready chan struct{}
	done  chan struct{}
	// dropped counts packets refused because the queue was full.
	dropped, droppedAudio int
}

type queuedPacket struct {
	buf  []byte
	addr netip.AddrPort
}

func newBatchConn(c *net.UDPConn) *batchConn {
	b := &batchConn{
		UDPConn: c,
		ready:   make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok && a.IP.To4() != nil && !a.IP.IsUnspecified() {
		b.batch = ipv4.NewPacketConn(c)
	} else {
		// A socket bound to every address carries IPv4 as IPv4-mapped IPv6.
		b.batch = ipv6.NewPacketConn(c)
	}
	go b.flush()
	return b
}

// WriteToAddrPort queues a copy of p for addr. It never blocks; a full queue drops the
// packet as a full socket buffer would.
func (b *batchConn) WriteToAddrPort(p []byte, addr netip.AddrPort) (int, error) {
	b.mu.Lock()
	if len(b.queue) >= queueLimit {
		b.dropped++
		// SRTP leaves the RTP version, marker and payload type in the clear.
		if len(p) >= 2 && p[0]>>6 == 2 && p[1]&0x7f == opusPayloadType {
			b.droppedAudio++
		}
		b.mu.Unlock()
		return len(p), nil
	}
	n := len(b.queue)
	if n < cap(b.queue) {
		b.queue = b.queue[:n+1]
	} else {
		b.queue = append(b.queue, queuedPacket{})
	}
	q := &b.queue[n]
	q.buf = append(q.buf[:0], p...)
	q.addr = addr
	b.mu.Unlock()
	select {
	case b.ready <- struct{}{}:
	default:
	}
	return len(p), nil
}

func (b *batchConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if a, ok := addr.(*net.UDPAddr); ok {
		return b.WriteToAddrPort(p, a.AddrPort())
	}
	return b.UDPConn.WriteTo(p, addr)
}

func (b *batchConn) ReadFromAddrPort(p []byte) (int, netip.AddrPort, error) {
	return b.ReadFromUDPAddrPort(p)
}

// Close stops the sender and closes the socket. Packets still queued are dropped.
func (b *batchConn) Close() error {
	err := b.UDPConn.Close()
	close(b.done)
	return err
}

func (b *batchConn) flush() {
	msgs := make([]ipv4.Message, batchSize)
	addrs := make([]net.UDPAddr, batchSize)
	ips := make([][net.IPv6len]byte, batchSize)
	for i := range msgs {
		msgs[i].Buffers = make([][]byte, 1)
		msgs[i].Addr = &addrs[i]
	}
	var out []queuedPacket
	reported := 0
	for {
		select {
		case <-b.done:
			return
		case <-b.ready:
		}
		// Swap the queue with the slice sent last time, so writers keep appending
		// while this goroutine sends without the lock.
		b.mu.Lock()
		out, b.queue = b.queue, out[:0]
		dropped, audio := b.dropped, b.droppedAudio
		b.mu.Unlock()
		if dropped > reported {
			slog.Warn("UDP send queue full, dropped packets", "total", dropped, "audio", audio)
			reported = dropped
		}
		for rest := out; len(rest) > 0; {
			n := min(len(rest), batchSize)
			for i, q := range rest[:n] {
				msgs[i].Buffers[0] = q.buf
				// A 16-byte IPv4-mapped address still goes out as IPv4, which a
				// dual-stack socket accepts.
				ips[i] = q.addr.Addr().As16()
				addrs[i].IP = ips[i][:]
				addrs[i].Port = int(q.addr.Port())
			}
			b.send(msgs[:n])
			rest = rest[n:]
		}
	}
}

// send writes msgs, skipping any one the kernel refuses, such as a packet to a client
// whose port is closed, so one bad address does not drop the rest of the batch.
func (b *batchConn) send(msgs []ipv4.Message) {
	for len(msgs) > 0 {
		n, err := b.batch.WriteBatch(msgs, 0)
		if err != nil {
			slog.Debug("UDP send", "to", msgs[0].Addr, "err", err)
			n = 1
		}
		msgs = msgs[n:]
	}
}
