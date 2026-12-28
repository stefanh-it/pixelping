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
	"time"
)

//go:embed banner.png
var bannerPNG []byte

const (
	startX          = 759
	startY          = 685
	pixelsPerSecond = 45000 // server limit is 48000 per /64
	batchSize       = 100
	checkTimeoutMs  = 2000
	checkAttempts   = 3
)

// pinger sends pixels without waiting for each reply.
type pinger interface {
	check(target netip.Addr, timeoutMs int) (bool, error)
	send(target netip.Addr) error
	// flush waits for outstanding replies and returns how many arrived.
	flush() int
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

func checkIPv6(connection pinger) error {
	target := netip.MustParseAddr("2001:678:ed0:1225::")
	lastError := errors.New("no reply")
	for range checkAttempts {
		ok, err := connection.check(target, checkTimeoutMs)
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
	connection, err := openPinger()
	if err != nil {
		fail("Cannot open ICMPv6: " + err.Error())
	}
	if err := checkIPv6(connection); err != nil {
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

	batchDuration := time.Second * batchSize / pixelsPerSecond
	for pass := 1; ; pass++ {
		rand.Shuffle(len(addresses), func(i, j int) { addresses[i], addresses[j] = addresses[j], addresses[i] })
		failed := 0
		var lastSendError error
		started := time.Now()
		deadline := started
		for index, address := range addresses {
			if index%batchSize == 0 {
				time.Sleep(time.Until(deadline))
				// Never catch up more than a short delay, to stay within the server limit.
				if time.Since(deadline) > 100*time.Millisecond {
					deadline = time.Now()
				}
				deadline = deadline.Add(batchDuration)
			}
			if err := connection.send(address); err != nil {
				failed++
				lastSendError = err
			}
		}
		sent := time.Since(started)
		replies := connection.flush()
		if pass%10 == 1 || failed > 0 {
			fmt.Printf("Pass %d: %.1f s, %d replies, %d errors\n", pass, sent.Seconds(), replies, failed)
		}
		if failed > 0 {
			fmt.Println("Last send error:", lastSendError)
			if failed == len(addresses) {
				time.Sleep(30 * time.Second)
			}
		}
	}
}
