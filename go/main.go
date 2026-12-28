package main

import (
	"bufio"
	"bytes"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"image/color"
	"image/png"
	"math/rand/v2"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed banner.png
var bannerPNG []byte

const (
	startX          = 759
	startY          = 685
	pixelsPerSecond = 10000 // server limit is 48000 per /64
	batchSize       = 100
	workerCount     = 256
	sendTimeoutMs   = 100
	checkTimeoutMs  = 2000
	checkAttempts   = 3
)

// pingFunc sends one echo request and reports whether the target replied.
type pingFunc func(target netip.Addr, timeoutMs int) (bool, error)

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

func checkIPv6(ping pingFunc) error {
	target := netip.MustParseAddr("2001:678:ed0:1225::")
	lastError := errors.New("no reply")
	for range checkAttempts {
		ok, err := ping(target, checkTimeoutMs)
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
	checkOnly := flag.Bool("check", false, "only test the IPv6 connection")
	flag.Parse()
	addresses, err := loadAddresses()
	if err != nil {
		fail("Cannot prepare banner: " + err.Error())
	}
	ping, err := openPinger()
	if err != nil {
		fail("Cannot open ICMPv6: " + err.Error())
	}
	if err := checkIPv6(ping); err != nil {
		fail(fmt.Sprintf(`No IPv6 connection to pixelpings (%v).
Your pixels would not arrive. What you can do:
  1. Open https://test-ipv6.com to check your connection.
  2. Enable IPv6 in your router, or ask your internet provider for it.`, err))
	}
	if *checkOnly {
		fmt.Println("IPv6 connection OK")
		return
	}

	fmt.Printf("IPv6 connection OK. Drawing %d pixels.\nClose this window or press Ctrl+C to stop.\n", len(addresses))

	var replies, sendErrors atomic.Int64
	var lastSendError atomic.Value
	var pending sync.WaitGroup
	queue := make(chan netip.Addr)
	for range workerCount {
		go func() {
			for address := range queue {
				ok, err := ping(address, sendTimeoutMs)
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
