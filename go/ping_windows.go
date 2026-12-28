package main

import (
	"errors"
	"net/netip"
	"sync"
	"syscall"
	"unsafe"
)

const (
	replyBufferSize  = 256
	replyStatusAt    = 28
	afInet6          = 23
	sendTimeoutMs    = 100
	errorReqTimedOut = syscall.Errno(11010)
	// High because Windows waits longer than the timeout for a missing reply.
	workerCount = 2048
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

type windowsPinger struct {
	handle  uintptr
	queue   chan netip.Addr
	pending sync.WaitGroup

	mutex     sync.Mutex
	replies   int
	lastError error
}

func openPinger() (pinger, error) {
	handle, _, callError := icmp6CreateFile.Call()
	if syscall.Handle(handle) == syscall.InvalidHandle {
		return nil, callError
	}
	p := &windowsPinger{handle: handle, queue: make(chan netip.Addr)}
	for range workerCount {
		go p.work()
	}
	return p, nil
}

func (p *windowsPinger) work() {
	for target := range p.queue {
		ok, err := p.check(target, sendTimeoutMs)
		p.mutex.Lock()
		if ok {
			p.replies++
		}
		if err != nil {
			p.lastError = err
		}
		p.mutex.Unlock()
		p.pending.Done()
	}
}

func (p *windowsPinger) echo(target netip.Addr, reply []byte, timeoutMs int) (uintptr, error) {
	source := sockaddrIn6{family: afInet6}
	destination := sockaddrIn6{family: afInet6, address: target.As16()}
	count, _, callError := icmp6SendEcho2.Call(
		p.handle, 0, 0, 0,
		uintptr(unsafe.Pointer(&source)),
		uintptr(unsafe.Pointer(&destination)),
		0, 0, 0,
		uintptr(unsafe.Pointer(&reply[0])),
		uintptr(len(reply)),
		uintptr(timeoutMs),
	)
	return count, callError
}

// send hands the pixel to a free worker and reports errors of earlier pixels.
func (p *windowsPinger) send(target netip.Addr) error {
	p.pending.Add(1)
	p.queue <- target
	p.mutex.Lock()
	defer p.mutex.Unlock()
	err := p.lastError
	p.lastError = nil
	return err
}

func (p *windowsPinger) flush() int {
	p.pending.Wait()
	p.mutex.Lock()
	defer p.mutex.Unlock()
	replies := p.replies
	p.replies = 0
	return replies
}

func (p *windowsPinger) check(target netip.Addr, timeoutMs int) (bool, error) {
	reply := make([]byte, replyBufferSize)
	count, callError := p.echo(target, reply, timeoutMs)
	if count == 0 {
		if errors.Is(callError, errorReqTimedOut) {
			return false, nil
		}
		return false, callError
	}
	return *(*uint32)(unsafe.Pointer(&reply[replyStatusAt])) == 0, nil
}
