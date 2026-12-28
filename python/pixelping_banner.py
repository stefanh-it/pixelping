#!/usr/bin/env python3
import argparse
import colorsys
import errno
import ipaddress
import random
import socket
import sys
import time
from pathlib import Path

from PIL import Image

ADDRESS_PREFIX = "2001:678:ed0:1225"
CANVAS_WIDTH = 2560
CANVAS_HEIGHT = 1440
START_X = 759
START_Y = 685
TARGET_WIDTH = 660
PIXELS_PER_SECOND = 45000
BATCH_SIZE = 100
BUFFER_BACKOFF_SECONDS = 0.05
RETRY_DELAY_SECONDS = 30
PASSES_PER_LOG_LINE = 40
RAINBOW_END_X = 365  # banner column in the gap after "Perfect"
RAINBOW_MAX_GRAY = 224  # lighter pixels are the white outline
RAINBOW_PERIOD_SECONDS = 12
HUE_STEPS = 120
STATIC_PASSES = 4  # the static part is spread over this many passes
ECHO_REQUEST = bytes([128, 0, 0, 0, 0, 0, 0, 0])
OPAQUE = 255
ALPHA_THRESHOLD = 128
CHECK_ATTEMPTS = 3
CHECK_TIMEOUT_SECONDS = 2
NO_IPV6_MESSAGE = """No IPv6 connection to pixelpings ({reason}).
Your pixels would not arrive. What you can do:
  1. Open https://test-ipv6.com to check your connection.
  2. Enable IPv6 in your router, or ask your internet provider for it.
  3. Or run this script on a server that has public IPv6."""


def load_banner(image_path):
    source = Image.open(image_path).convert("RGBA")
    target_height = round(source.height * TARGET_WIDTH / source.width)
    banner = source.resize((TARGET_WIDTH, target_height), Image.Resampling.LANCZOS)
    alpha = banner.getchannel("A").point(lambda value: OPAQUE if value >= ALPHA_THRESHOLD else 0)
    banner.putalpha(alpha)
    return banner


def build_rainbow_colors():
    colors = []
    for hue_step in range(HUE_STEPS):
        rainbow = colorsys.hsv_to_rgb(hue_step / HUE_STEPS, 1, 1)
        shades = []
        for gray in range(256):
            red, green, blue = (round(gray + channel * (255 - gray)) for channel in rainbow)
            shades.append(f"{red:02x}{green:02x}:{blue:02x}00")
        colors.append(shades)
    return colors


def build_pixels(banner):
    if START_X + banner.width > CANVAS_WIDTH or START_Y + banner.height > CANVAS_HEIGHT:
        raise ValueError("Banner does not fit on the canvas at the configured position")

    static_pixels = []
    rainbow_pixels = []
    for offset_y in range(banner.height):
        for offset_x in range(banner.width):
            red, green, blue, alpha = banner.getpixel((offset_x, offset_y))
            if alpha != OPAQUE:
                continue
            position = f"{ADDRESS_PREFIX}:{START_X + offset_x}:{START_Y + offset_y}:"
            if offset_x < RAINBOW_END_X and red < RAINBOW_MAX_GRAY:
                hue_step = offset_x * HUE_STEPS // RAINBOW_END_X
                rainbow_pixels.append((position, hue_step, red))
            else:
                address = f"{position}{red:02x}{green:02x}:{blue:02x}00"
                static_pixels.append((address, None, None))
    return static_pixels, rainbow_pixels


def resolve_addresses(pixels, rainbow_colors, now):
    shift = int(now / RAINBOW_PERIOD_SECONDS * HUE_STEPS)
    return [
        address if hue_step is None else address + rainbow_colors[(hue_step - shift) % HUE_STEPS][gray]
        for address, hue_step, gray in pixels
    ]


def open_socket():
    return socket.socket(socket.AF_INET6, socket.SOCK_DGRAM, socket.IPPROTO_ICMPV6)


def check_ipv6(icmp_socket):
    target = str(ipaddress.IPv6Address(f"{ADDRESS_PREFIX}::"))
    icmp_socket.settimeout(CHECK_TIMEOUT_SECONDS)
    reason = "no reply"
    for _ in range(CHECK_ATTEMPTS):
        try:
            icmp_socket.sendto(ECHO_REQUEST, (target, 0))
            icmp_socket.recv(1024)
            icmp_socket.settimeout(None)
            return
        except TimeoutError:
            reason = "no reply"
        except OSError as error:
            reason = error.strerror
            time.sleep(CHECK_TIMEOUT_SECONDS)
    sys.exit(NO_IPV6_MESSAGE.format(reason=reason))


def send_packet(icmp_socket, address):
    while True:
        try:
            icmp_socket.sendto(ECHO_REQUEST, (address, 0))
            return
        except OSError as error:
            if error.errno != errno.ENOBUFS:
                raise
            print("Send buffer full, backing off", file=sys.stderr, flush=True)
            time.sleep(BUFFER_BACKOFF_SECONDS)


def send_pass(icmp_socket, pixels, rainbow_colors):
    batch_duration = BATCH_SIZE / PIXELS_PER_SECOND
    for batch_start in range(0, len(pixels), BATCH_SIZE):
        now = time.monotonic()
        deadline = now + batch_duration
        batch = pixels[batch_start : batch_start + BATCH_SIZE]
        for address in resolve_addresses(batch, rainbow_colors, now):
            send_packet(icmp_socket, address)
        time.sleep(max(0.0, deadline - time.monotonic()))


def run(icmp_socket, static_pixels, rainbow_pixels):
    rainbow_colors = build_rainbow_colors()
    pass_number = 0
    while True:
        pass_number += 1
        pixels = rainbow_pixels + static_pixels[pass_number % STATIC_PASSES :: STATIC_PASSES]
        random.shuffle(pixels)
        started = time.monotonic()
        try:
            send_pass(icmp_socket, pixels, rainbow_colors)
        except OSError as error:
            print(f"Send failed: {error}", file=sys.stderr, flush=True)
            time.sleep(RETRY_DELAY_SECONDS)
            continue
        if pass_number % PASSES_PER_LOG_LINE == 1:
            duration = time.monotonic() - started
            print(f"Pass {pass_number} done in {duration:.1f} s", flush=True)


def parse_arguments():
    parser = argparse.ArgumentParser(description="Draw an image on pixelpings.ffmuc.net")
    parser.add_argument("image", type=Path)
    parser.add_argument("--preview", type=Path, help="write the scaled banner and exit")
    parser.add_argument("--check", action="store_true", help="only test the IPv6 connection")
    return parser.parse_args()


def main():
    arguments = parse_arguments()
    try:
        banner = load_banner(arguments.image)
        static_pixels, rainbow_pixels = build_pixels(banner)
    except (OSError, ValueError) as error:
        sys.exit(f"Cannot prepare banner: {error}")

    pixel_count = len(static_pixels) + len(rainbow_pixels)
    print(f"{banner.width}x{banner.height}, {pixel_count} pixels", flush=True)
    if arguments.preview:
        banner.save(arguments.preview)
        return
    try:
        with open_socket() as icmp_socket:
            check_ipv6(icmp_socket)
            print("IPv6 connection OK", flush=True)
            if not arguments.check:
                run(icmp_socket, static_pixels, rainbow_pixels)
    except PermissionError:
        sys.exit("ICMPv6 socket not allowed, check net.ipv4.ping_group_range")
    except OSError as error:
        sys.exit(f"Cannot open ICMPv6 socket: {error}")
    except KeyboardInterrupt:
        print("Stopped")


if __name__ == "__main__":
    main()
