// Package rtcnet binds Pion WebRTC UDP sockets to a specific network interface
// so ICE discovery and peer checks stay on the chosen route on split-VPN hosts.
package rtcnet

import (
	"errors"
	"net"
	"syscall"

	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
)

// InterfaceNet wraps pion's stdnet and pins UDP sockets to a chosen interface.
type InterfaceNet struct {
	transport.Net
	Iface net.Interface
}

// NewInterfaceNet returns an InterfaceNet bound to the active OS interface name.
func NewInterfaceNet(name string) (*InterfaceNet, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return nil, err
	}
	if iface.Flags&net.FlagUp == 0 {
		return nil, errors.New("RTC interface is down")
	}
	base, err := stdnet.NewNet()
	if err != nil {
		return nil, err
	}
	return &InterfaceNet{Net: base, Iface: *iface}, nil
}

func (n *InterfaceNet) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, addr)
	if err != nil {
		return nil, err
	}
	socket, ok := conn.(syscall.Conn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("RTC UDP socket does not support interface binding")
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	var bindErr error
	err = raw.Control(func(fd uintptr) { bindErr = bindInterface(fd, network, n.Iface) })
	if err != nil || bindErr != nil {
		_ = conn.Close()
		return nil, errors.Join(err, bindErr)
	}
	return conn, nil
}
