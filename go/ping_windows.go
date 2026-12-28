package main

import (
	"errors"
	"net/netip"
	"syscall"
	"unsafe"
)

const (
	replyBufferSize = 256
	// High because Windows waits longer than the timeout for a missing reply.
	workerCount      = 2048
	replyStatusAt    = 28
	afInet6          = 23
	errorReqTimedOut = syscall.Errno(11010)
)

var (
	iphlpapi        = syscall.NewLazyDLL("iphlpapi.dll")
	icmp6CreateFile = iphlpapi.NewProc("Icmp6CreateFile")
	icmp6SendEcho2  = iphlpapi.NewProc("Icmp6SendEcho2")
)

type sockaddrIn6 struct {
	family   uint16
	port     uint16
	flowInfo uint32
	address  [16]byte
	scopeID  uint32
}

func openPinger() (pingFunc, error) {
	handle, _, callError := icmp6CreateFile.Call()
	if syscall.Handle(handle) == syscall.InvalidHandle {
		return nil, callError
	}
	return func(target netip.Addr, timeoutMs int) (bool, error) {
		source := sockaddrIn6{family: afInet6}
		destination := sockaddrIn6{family: afInet6, address: target.As16()}
		var reply [replyBufferSize]byte
		count, _, callError := icmp6SendEcho2.Call(
			handle, 0, 0, 0,
			uintptr(unsafe.Pointer(&source)),
			uintptr(unsafe.Pointer(&destination)),
			0, 0, 0,
			uintptr(unsafe.Pointer(&reply[0])),
			uintptr(len(reply)),
			uintptr(timeoutMs),
		)
		if count == 0 {
			if errors.Is(callError, errorReqTimedOut) {
				return false, nil
			}
			return false, callError
		}
		status := *(*uint32)(unsafe.Pointer(&reply[replyStatusAt]))
		return status == 0, nil
	}, nil
}
