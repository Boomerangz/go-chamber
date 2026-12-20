package rtcnet

import (
	"errors"
	"net"
	"testing"

	"github.com/pion/transport/v5"
)

type stubNet struct {
	transport.Net
	err error
}

func (s stubNet) ListenUDP(string, *net.UDPAddr) (transport.UDPConn, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &stubUDPConn{}, nil
}

type stubUDPConn struct{ transport.UDPConn }

func (stubUDPConn) Close() error { return nil }

func TestNewInterfaceNetMissing(t *testing.T) {
	if _, err := NewInterfaceNet("go-chamber-nonexistent-iface0"); err == nil {
		t.Fatal("expected error for nonexistent interface")
	}
}

func TestInterfaceNetErrors(t *testing.T) {
	n := &InterfaceNet{Net: stubNet{err: errors.New("listen failed")}}
	if _, err := n.ListenUDP("udp4", nil); err == nil {
		t.Fatal("expected listen error")
	}
	n2 := &InterfaceNet{Net: stubNet{}}
	if _, err := n2.ListenUDP("udp4", nil); err == nil {
		t.Fatal("expected unsupported syscall.Conn error")
	}
}

func TestInterfaceNetLoopbackUDP(t *testing.T) {
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var lo string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 && iface.Flags&net.FlagUp != 0 {
			lo = iface.Name
			break
		}
	}
	if lo == "" {
		t.Skip("no up loopback interface")
	}
	inet, err := NewInterfaceNet(lo)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := inet.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Skipf("loopback UDP bind skipped on this host: %v", err)
	}
	_ = conn.Close()
	if conn6, err := inet.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback, Port: 0}); err == nil {
		_ = conn6.Close()
	}
}
