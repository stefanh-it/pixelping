# pixelping

Zeichnet das Perfect-Chaos-Logo auf [pixelpings.ffmuc.net](https://pixelpings.ffmuc.net/).
Ein ICMPv6-Echo ist ein Pixel.

**Du brauchst öffentliches IPv6.** Testen kannst du das auf <https://test-ipv6.com>.

## Windows

1. `pixelping.exe` aus dem [neuesten Release](https://github.com/natiT/pixelping/releases/latest) laden.
2. Doppelklick. Adminrechte sind nicht nötig.
3. Zum Stoppen das Fenster schließen.

Die Meldungen im Programm sind auf Englisch. Das Zeichnen unter echtem Windows ist noch nicht getestet.

### SmartScreen und Defender

Das Programm ist nicht signiert, deshalb kann Windows warnen.

- **SmartScreen** („Der Computer wurde durch Windows geschützt“): **Weitere Informationen**,
  dann **Trotzdem ausführen**.
- **Defender** entfernt die Datei: **Windows-Sicherheit > Viren- & Bedrohungsschutz >
  Schutzverlauf**, Eintrag auswählen und **Zulassen**.

Mach das nur, wenn du die Datei aus diesem Repository geladen oder selbst gebaut hast.
Schalte den Defender nicht ab.

### Selbst bauen

Mit [Go](https://go.dev/dl/):

```
cd go
go build -o pixelping.exe .
```

## Linux

Du hast die Wahl: fertiges Binary oder Python-Script.

### Binary (x86-64, ohne Abhängigkeiten)

`pixelping-linux-amd64` aus dem [neuesten Release](https://github.com/natiT/pixelping/releases/latest) laden.

```
chmod +x pixelping-linux-amd64
./pixelping-linux-amd64 --check   # nur IPv6 testen
./pixelping-linux-amd64           # zeichnen, Strg+C stoppt
```

### Python-Script

Benötigt Python 3 und Pillow.

```
sudo pacman -S python-pillow     # Arch, CachyOS
sudo apt install python3-pil     # Debian, Ubuntu
sudo dnf install python3-pillow   # Fedora
```

```
cd python
python3 pixelping_banner.py banner.png --check   # nur IPv6 testen
python3 pixelping_banner.py banner.png           # zeichnen, Strg+C stoppt
```

Bei der Meldung „ICMPv6 socket not allowed“:

```
sudo sysctl -w net.ipv4.ping_group_range="0 2147483647"
```

### Als Dienst laufen lassen

```
mkdir -p ~/pixelping ~/.config/systemd/user
cp pixelping_banner.py banner.png ~/pixelping/
cp pixelping-banner.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now pixelping-banner
loginctl enable-linger     # läuft auch nach dem Abmelden weiter
```

## Einstellungen

Position: `START_X` / `START_Y` in `python/pixelping_banner.py`,
`startX` / `startY` in `go/main.go`.

Regenbogen über „Perfect“: `RAINBOW_PERIOD_SECONDS` (Python) / `rainbowPeriod` (Go) ist die Dauer eines
Durchlaufs, `RAINBOW_END_X` / `rainbowEndX` die Spalte, an der er endet.

Script und Binaries senden bis zu 45.000 Pixel pro Sekunde. Das Limit des Servers steht unter
<https://pixelpings.ffmuc.net/api/config> (am 28.12.2026: 48.000 pro /64). Bitte nicht überschreiten.
