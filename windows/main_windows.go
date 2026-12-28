package main

import (
	"bufio"
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"image/color"
	"image/png"
	"math/rand/v2"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

//go:embed banner.png
var bannerPNG []byte

const (
	startX           = 759
	startY           = 685
	pixelsPerSecond  = 10000 // server limit is 48000 per /64
	batchSize        = 100
	workerCount      = 256
	sendTimeoutMs    = 100
	checkTimeoutMs   = 2000
	checkAttempts    = 3
	replyBufferSize  = 256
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

// ping sends one echo request and reports whether the target replied.
func ping(handle uintptr, target netip.Addr, timeoutMs int) (bool, error) {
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
}

func loadAddresses() ([]netip.Addr, error) {
	banner, err := png.Decode(bytes.NewReader(bannerPNG))
	if err != nil {
		return nil, err
	}
	var addresses []netip.Addr
	bounds := banner.Bounds()
	for y := range bounds.Dy() {
		for x := range bounds.Dx() {
			pixel := color.NRGBAModel.Convert(banner.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.NRGBA)
			if pixel.A != 255 {
				continue
			}
			text := fmt.Sprintf("2001:678:ed0:1225:%d:%d:%02x%02x:%02x00",
				startX+x, startY+y, pixel.R, pixel.G, pixel.B)
			address, err := netip.ParseAddr(text)
			if err != nil {
				return nil, err
			}
			addresses = append(addresses, address)
		}
	}
	return addresses, nil
}

func checkIPv6(handle uintptr) error {
	target := netip.MustParseAddr("2001:678:ed0:1225::")
	lastError := errors.New("no reply")
	for range checkAttempts {
		ok, err := ping(handle, target, checkTimeoutMs)
		if ok {
			return nil
		}
		if err != nil {
			lastError = err
			time.Sleep(time.Second)
		}
	}
	return lastError
}

func fail(message string) {
	fmt.Println(message)
	fmt.Println("\nPress Enter to close.")
	bufio.NewReader(os.Stdin).ReadString('\n')
	os.Exit(1)
}

func main() {
	addresses, err := loadAddresses()
	if err != nil {
		fail("Cannot prepare banner: " + err.Error())
	}
	handle, _, callError := icmp6CreateFile.Call()
	if syscall.Handle(handle) == syscall.InvalidHandle {
		fail("Cannot open ICMPv6: " + callError.Error())
	}
	if err := checkIPv6(handle); err != nil {
		fail(fmt.Sprintf(`No IPv6 connection to pixelpings (%v).
Your pixels would not arrive. What you can do:
  1. Open https://test-ipv6.com to check your connection.
  2. Enable IPv6 in your router, or ask your internet provider for it.`, err))
	}
	fmt.Printf("IPv6 connection OK. Drawing %d pixels.\nClose this window to stop.\n", len(addresses))

	var replies, sendErrors atomic.Int64
	var lastSendError atomic.Value
	var pending sync.WaitGroup
	queue := make(chan netip.Addr)
	for range workerCount {
		go func() {
			for address := range queue {
				ok, err := ping(handle, address, sendTimeoutMs)
				if ok {
					replies.Add(1)
				}
				if err != nil {
					sendErrors.Add(1)
					lastSendError.Store(err.Error())
				}
				pending.Done()
			}
		}()
	}

	batchDuration := time.Second * batchSize / pixelsPerSecond
	for pass := 1; ; pass++ {
		rand.Shuffle(len(addresses), func(i, j int) { addresses[i], addresses[j] = addresses[j], addresses[i] })
		replies.Store(0)
		sendErrors.Store(0)
		started := time.Now()
		deadline := started
		for index, address := range addresses {
			if index%batchSize == 0 {
				time.Sleep(time.Until(deadline))
				deadline = time.Now().Add(batchDuration)
			}
			pending.Add(1)
			queue <- address
		}
		pending.Wait()
		fmt.Printf("Pass %d: %.1f s, %d replies, %d errors\n",
			pass, time.Since(started).Seconds(), replies.Load(), sendErrors.Load())
		if failed := sendErrors.Load(); failed > 0 {
			fmt.Println("Last send error:", lastSendError.Load())
			if failed == int64(len(addresses)) {
				time.Sleep(30 * time.Second)
			}
		}
	}
}
