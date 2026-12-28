package main

import (
	"errors"
	"net/netip"
	"syscall"
	"unsafe"
)

const (
	replyBufferSize  = 256
	replyStatusAt    = 28
	afInet6          = 23
	sendTimeoutMs    = 100
	errorReqTimedOut = syscall.Errno(11010)
	errorNoMemory    = syscall.Errno(8)
	// Windows waits longer than the timeout for a missing reply, so many
	// requests must be outstanding at once.
	slotCount = 32768
)

var (
	iphlpapi        = syscall.NewLazyDLL("iphlpapi.dll")
	icmp6CreateFile = iphlpapi.NewProc("Icmp6CreateFile")
	icmp6SendEcho2  = iphlpapi.NewProc("Icmp6SendEcho2")
	icmp6ParseReply = iphlpapi.NewProc("Icmp6ParseReplies")
	kernel32        = syscall.NewLazyDLL("kernel32.dll")
	createEventProc = kernel32.NewProc("CreateEventW")
)

type sockaddrIn6 struct {
	family   uint16
	port     uint16
	flowInfo uint32
	address  [16]byte
	scopeID  uint32
}

// slot holds the memory of one request until Windows signals its event.
type slot struct {
	event uintptr
	busy  bool
	reply [replyBufferSize]byte
}

type windowsPinger struct {
	handle  uintptr
	slots   []slot
	sent    int
	done    int
	replies int
}

func openPinger() (pinger, error) {
	handle, _, callError := icmp6CreateFile.Call()
	if syscall.Handle(handle) == syscall.InvalidHandle {
		return nil, callError
	}
	p := &windowsPinger{handle: handle, slots: make([]slot, slotCount)}
	for i := range p.slots {
		event, _, callError := createEventProc.Call(0, 0, 0, 0)
		if event == 0 {
			return nil, callError
		}
		p.slots[i].event = event
	}
	return p, nil
}

func (p *windowsPinger) echo(target netip.Addr, event uintptr, reply []byte, timeoutMs int) (uintptr, error) {
	source := sockaddrIn6{family: afInet6}
	destination := sockaddrIn6{family: afInet6, address: target.As16()}
	count, _, callError := icmp6SendEcho2.Call(
		p.handle, event, 0, 0,
		uintptr(unsafe.Pointer(&source)),
		uintptr(unsafe.Pointer(&destination)),
		0, 0, 0,
		uintptr(unsafe.Pointer(&reply[0])),
		uintptr(len(reply)),
		uintptr(timeoutMs),
	)
	return count, callError
}

// finish waits for the request in the slot and counts its reply.
func (p *windowsPinger) finish(s *slot) error {
	if !s.busy {
		return nil
	}
	if _, err := syscall.WaitForSingleObject(syscall.Handle(s.event), syscall.INFINITE); err != nil {
		return err
	}
	s.busy = false
	count, _, _ := icmp6ParseReply.Call(uintptr(unsafe.Pointer(&s.reply[0])), replyBufferSize)
	if count > 0 && *(*uint32)(unsafe.Pointer(&s.reply[replyStatusAt])) == 0 {
		p.replies++
	}
	return nil
}

// finishOldest waits for the oldest outstanding request.
func (p *windowsPinger) finishOldest() error {
	err := p.finish(&p.slots[p.done%len(p.slots)])
	p.done++
	return err
}

func (p *windowsPinger) send(target netip.Addr) error {
	if p.sent-p.done == len(p.slots) {
		if err := p.finishOldest(); err != nil {
			return err
		}
	}
	s := &p.slots[p.sent%len(p.slots)]
	for {
		count, callError := p.echo(target, s.event, s.reply[:], sendTimeoutMs)
		if count != 0 || errors.Is(callError, syscall.ERROR_IO_PENDING) {
			s.busy = count == 0
			p.sent++
			return nil
		}
		// Windows limits the outstanding requests, so wait for one to finish.
		if !errors.Is(callError, errorNoMemory) || p.done == p.sent {
			return callError
		}
		if err := p.finishOldest(); err != nil {
			return err
		}
	}
}

func (p *windowsPinger) flush() int {
	for p.done < p.sent {
		if err := p.finishOldest(); err != nil {
			// Reusing memory that Windows may still write to is not safe.
			fail("Waiting for replies failed: " + err.Error())
		}
	}
	replies := p.replies
	p.replies = 0
	return replies
}

func (p *windowsPinger) check(target netip.Addr, timeoutMs int) (bool, error) {
	reply := make([]byte, replyBufferSize)
	count, callError := p.echo(target, 0, reply, timeoutMs)
	if count == 0 {
		if errors.Is(callError, errorReqTimedOut) {
			return false, nil
		}
		return false, callError
	}
	return *(*uint32)(unsafe.Pointer(&reply[replyStatusAt])) == 0, nil
}
