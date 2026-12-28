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
	"math"
	"math/rand/v2"
	"net/netip"
	"os"
	"time"
)

//go:embed banner.png
var bannerPNG []byte

const (
	startX         = 759
	startY         = 685
	batchSize      = 100
	checkTimeoutMs = 2000
	checkAttempts  = 3

	rainbowEndX    = 365 // banner column in the gap after "Perfect"
	rainbowMaxGray = 224 // lighter pixels are the white outline
	rainbowPeriod  = 12 * time.Second
	staticPasses   = 4 // the static part is spread over this many passes
)

// pinger sends pixels without waiting for each reply.
type pinger interface {
	check(target netip.Addr, timeoutMs int) (bool, error)
	send(target netip.Addr) error
	// flush waits for outstanding replies and returns how many arrived.
	flush() int
}

type pixel struct {
	address   netip.Addr
	isRainbow bool
	hue       float64 // 0 to 1, before the animation shift
	gray      uint8
}

// addressAt returns the address with the pixel's color at the given moment.
func (p pixel) addressAt(elapsed time.Duration) netip.Addr {
	if !p.isRainbow {
		return p.address
	}
	hue := p.hue - elapsed.Seconds()/rainbowPeriod.Seconds()
	bytes := p.address.As16()
	// Red, green and blue are the same wave, shifted by a third each.
	for channel, offset := range [3]float64{0, 2.0 / 3, 1.0 / 3} {
		position := hue + offset
		position -= math.Floor(position)
		level := min(max(math.Abs(position*6-3)-1, 0), 1)
		bytes[12+channel] = uint8(math.Round(float64(p.gray) + level*float64(255-p.gray)))
	}
	return netip.AddrFrom16(bytes)
}

func loadPixels() (staticPixels, rainbowPixels []pixel, err error) {
	banner, err := png.Decode(bytes.NewReader(bannerPNG))
	if err != nil {
		return nil, nil, err
	}
	bounds := banner.Bounds()
	for y := range bounds.Dy() {
		for x := range bounds.Dx() {
			rgba := color.NRGBAModel.Convert(banner.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.NRGBA)
			if rgba.A != 255 {
				continue
			}
			text := fmt.Sprintf("2001:678:ed0:1225:%d:%d:%02x%02x:%02x00",
				startX+x, startY+y, rgba.R, rgba.G, rgba.B)
			address, err := netip.ParseAddr(text)
			if err != nil {
				return nil, nil, err
			}
			if x < rainbowEndX && rgba.R < rainbowMaxGray {
				hue := float64(x) / rainbowEndX
				rainbowPixels = append(rainbowPixels, pixel{address: address, isRainbow: true, hue: hue, gray: rgba.R})
			} else {
				staticPixels = append(staticPixels, pixel{address: address})
			}
		}
	}
	return staticPixels, rainbowPixels, nil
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
	staticPixels, rainbowPixels, err := loadPixels()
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

	fmt.Printf("IPv6 connection OK. Drawing %d pixels.\nClose this window or press Ctrl+C to stop.\n", len(staticPixels)+len(rainbowPixels))

	batchDuration := time.Second * batchSize / pixelsPerSecond
	animationStart := time.Now()
	for pass := 1; ; pass++ {
		pixels := append([]pixel(nil), rainbowPixels...)
		for i := pass % staticPasses; i < len(staticPixels); i += staticPasses {
			pixels = append(pixels, staticPixels[i])
		}
		rand.Shuffle(len(pixels), func(i, j int) { pixels[i], pixels[j] = pixels[j], pixels[i] })
		failed := 0
		var lastSendError error
		started := time.Now()
		deadline := started
		for index, pixel := range pixels {
			if index%batchSize == 0 {
				time.Sleep(time.Until(deadline))
				// Never catch up more than a short delay, to stay within the server limit.
				if time.Since(deadline) > 100*time.Millisecond {
					deadline = time.Now()
				}
				deadline = deadline.Add(batchDuration)
			}
			if err := connection.send(pixel.addressAt(time.Since(animationStart))); err != nil {
				failed++
				lastSendError = err
			}
		}
		sent := time.Since(started)
		replies := connection.flush()
		if pass%passesPerLogLine == 1%passesPerLogLine || failed > 0 {
			fmt.Printf("Pass %d: %.1f s, %d replies, %d errors\n", pass, sent.Seconds(), replies, failed)
		}
		if failed > 0 {
			fmt.Println("Last send error:", lastSendError)
			if failed == len(pixels) {
				time.Sleep(30 * time.Second)
			}
		}
	}
}
