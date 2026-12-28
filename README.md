# pixelping

Draws the Perfect Chaos logo on [pixelpings.ffmuc.net](https://pixelpings.ffmuc.net/).
One ICMPv6 echo request is one pixel.

**You need a public IPv6 connection.** Test it at <https://test-ipv6.com>.

## Windows

Download `pixelping.exe` from the [latest release](https://github.com/natiT/pixelping/releases/latest),
or build it yourself (needs [Go](https://go.dev/dl/)):

```
cd windows
go build -o pixelping.exe .
```

Double-click `pixelping.exe`. No admin rights needed. Close the window to stop.

Drawing on real Windows has not been tested yet.

### SmartScreen and Defender

The program is not signed, so Windows may warn you.

- **SmartScreen** ("Windows protected your PC"): click **More info**, then **Run anyway**.
- **Defender** removes the file: open **Windows Security > Virus & threat protection >
  Protection history**, select the entry and choose **Allow**.

Only do this if you built the file yourself or downloaded it from this repository.
Do not turn Defender off.

## Linux

Needs Python 3 and Pillow.

```
sudo pacman -S python-pillow     # Arch, CachyOS
sudo apt install python3-pil     # Debian, Ubuntu
```

```
cd python
python3 pixelping_banner.py banner.png --check   # test IPv6 only
python3 pixelping_banner.py banner.png           # draw, Ctrl+C to stop
```

If you get "ICMPv6 socket not allowed":

```
sudo sysctl -w net.ipv4.ping_group_range="0 2147483647"
```

### Run as a service

```
mkdir -p ~/pixelping ~/.config/systemd/user
cp pixelping_banner.py banner.png ~/pixelping/
cp pixelping-banner.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now pixelping-banner
loginctl enable-linger     # keep running after logout
```

## Settings

Position: `START_X` / `START_Y` in `python/pixelping_banner.py`,
`startX` / `startY` in `windows/main_windows.go`.

The script sends 10,000 pixels per second. The server limit is published at
<https://pixelpings.ffmuc.net/api/config> (48,000 per /64 on 2026-12-28). Do not go above it.
