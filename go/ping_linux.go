package main

import (
	"errors"
	"fmt"
	"net/netip"
	"syscall"
	"time"
)

const (
	echoRequestType = 128
	workerCount     = 256
)

// openPinger uses unprivileged ICMPv6 sockets, one for each concurrent ping.
func openPinger() (pingFunc, error) {
	sockets := make(chan int, workerCount)
	for range workerCount {
		socket, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_DGRAM, syscall.IPPROTO_ICMPV6)
		if errors.Is(err, syscall.EACCES) {
			return nil, fmt.Errorf("%w, check net.ipv4.ping_group_range", err)
		}
		if err != nil {
			return nil, err
		}
		sockets <- socket
	}
	return func(target netip.Addr, timeoutMs int) (bool, error) {
		socket := <-sockets
		defer func() { sockets <- socket }()

		timeout := syscall.NsecToTimeval((time.Duration(timeoutMs) * time.Millisecond).Nanoseconds())
		if err := syscall.SetsockoptTimeval(socket, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &timeout); err != nil {
			return false, err
		}
		request := []byte{echoRequestType, 0, 0, 0, 0, 0, 0, 0}
		destination := &syscall.SockaddrInet6{Addr: target.As16()}
		if err := syscall.Sendto(socket, request, 0, destination); err != nil {
			return false, err
		}
		deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
		reply := make([]byte, 64)
		for time.Now().Before(deadline) {
			_, from, err := syscall.Recvfrom(socket, reply, 0)
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			if errors.Is(err, syscall.EAGAIN) {
				break
			}
			if err != nil {
				return false, err
			}
			// Late replies to earlier pixels are skipped.
			if source, ok := from.(*syscall.SockaddrInet6); ok && source.Addr == destination.Addr {
				return true, nil
			}
		}
		return false, nil
	}, nil
}
