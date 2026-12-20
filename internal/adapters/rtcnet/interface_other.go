//go:build !darwin && !linux

package rtcnet

import (
	"errors"
	"net"
)

func bindInterface(uintptr, string, net.Interface) error {
	return errors.New("RTC interface binding is unsupported on this platform")
}
