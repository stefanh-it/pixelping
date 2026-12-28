package main

import (
	"errors"
	"fmt"
	"net/netip"
	"syscall"
	"time"
)

const (
	echoRequestType  = 128
	pixelsPerSecond  = 45000 // server limit is 48000 per /64
	passesPerLogLine = 10
	bufferBackoff    = 10 * time.Millisecond
	lateReplyWait    = 100 * time.Millisecond
)

type linuxPinger struct {
	socket  int
	sent    int
	replies int
}

// openPinger uses an unprivileged ICMPv6 socket.
func openPinger() (pinger, error) {
	socket, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_DGRAM, syscall.IPPROTO_ICMPV6)
	if errors.Is(err, syscall.EACCES) {
		return nil, fmt.Errorf("%w, check net.ipv4.ping_group_range", err)
	}
	if err != nil {
		return nil, err
	}
	return &linuxPinger{socket: socket}, nil
}

func (p *linuxPinger) send(target netip.Addr) error {
	request := []byte{echoRequestType, 0, 0, 0, 0, 0, 0, 0}
	destination := &syscall.SockaddrInet6{Addr: target.As16()}
	for {
		err := syscall.Sendto(p.socket, request, 0, destination)
		if errors.Is(err, syscall.ENOBUFS) {
			time.Sleep(bufferBackoff)
			continue
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if p.sent++; p.sent%batchSize == 0 {
			p.drain()
		}
		return err
	}
}

func (p *linuxPinger) drain() {
	reply := make([]byte, 64)
	for {
		// Any error ends draining, send errors are reported by send.
		if _, _, err := syscall.Recvfrom(p.socket, reply, syscall.MSG_DONTWAIT); err != nil {
			return
		}
		p.replies++
	}
}

func (p *linuxPinger) flush() int {
	time.Sleep(lateReplyWait)
	p.drain()
	replies := p.replies
	p.replies = 0
	return replies
}

func (p *linuxPinger) check(target netip.Addr, timeoutMs int) (bool, error) {
	timeout := syscall.NsecToTimeval((time.Duration(timeoutMs) * time.Millisecond).Nanoseconds())
	if err := syscall.SetsockoptTimeval(p.socket, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &timeout); err != nil {
		return false, err
	}
	if err := p.send(target); err != nil {
		return false, err
	}
	reply := make([]byte, 64)
	for {
		_, _, err := syscall.Recvfrom(p.socket, reply, 0)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if errors.Is(err, syscall.EAGAIN) {
			return false, nil
		}
		return err == nil, err
	}
}
